<?php

namespace App\Services;

use App\Agent\AgentClient;
use App\Agent\AgentException;
use App\Enums\AccountStatus;
use App\Enums\DomainStatus;
use App\Enums\DomainType;
use App\Enums\FtpAccountStatus;
use App\Enums\Role;
use App\Listeners\ApplyFtpTaskResult;
use App\Models\Domain;
use App\Models\FtpAccount;
use App\Models\User;
use App\Support\AccountLimits;
use App\Support\CryptPassword;
use App\Support\FtpDirectory;
use Illuminate\Database\UniqueConstraintViolationException;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Validator;
use Illuminate\Validation\ValidationException;

/**
 * Adds, changes and removes the FTP logins of hosting accounts.
 *
 * Pure-FTPd reads the logins straight from the panel's database (the
 * v_ftp_users view), so a new password or a removed login takes effect at
 * the next sign-in. Only a login's folder needs the agent, which creates it
 * as the account's; the login is ready once that is done
 * ({@see ApplyFtpTaskResult}).
 *
 * A login may have an FTP quota, which Pure-FTPd enforces with a .ftpquota
 * file in its folder. Pure-FTPd only counts what passes through it, so the
 * agent counts the folder when a quota is given and every night
 * ({@see self::recountQuotas()}), which takes in files that arrived through
 * the file manager, SFTP or the website itself.
 */
class FtpService
{
    /**
     * The longest login Pure-FTPd and the database accept.
     */
    public const MAX_LOGIN = 128;

    /**
     * What a login is called before "@<domain>".
     */
    public const NAME_PATTERN = '/^[a-z0-9]([a-z0-9._-]*[a-z0-9])?$/D';

    /**
     * The largest FTP quota, in megabytes (1 TB).
     */
    public const MAX_QUOTA_MB = 1_048_576;

    public function __construct(
        private TaskDispatcher $tasks,
        private AuditLogger $audit,
        private AgentClient $agent,
    ) {}

    /**
     * Add the login <name>@<domain> to the account, shut in $directory of
     * its home, within its package's FTP limit.
     *
     * @param  string  $name  Already validated.
     * @param  string  $directory  Relative to the home, already validated; "" is the whole home.
     * @param  int|null  $quotaMb  Already validated; null is no limit.
     *
     * @throws ValidationException
     */
    public function create(User $account, string $name, int $domainId, string $directory, string $password, ?int $quotaMb, User $actor): FtpAccount
    {
        return $this->add($account, $name, $domainId, $directory, FtpAccount::hashPassword($password), $quotaMb, $actor);
    }

    /**
     * The FTP logins of the account, for a backup.
     *
     * @return list<array{name: string, domain: string, directory: string, password_hash: string, quota_mb: int|null}>
     */
    public function backupSettings(User $account): array
    {
        return array_values($account->ftpAccounts()->with('domain')->orderBy('id')->get()->map(fn (FtpAccount $ftpAccount): array => [
            'name' => (string) strstr($ftpAccount->login, '@', true),
            'domain' => $ftpAccount->domain->name,
            'directory' => $ftpAccount->directory,
            'password_hash' => $ftpAccount->password_hash,
            'quota_mb' => $ftpAccount->quota_mb,
        ])->all());
    }

    /**
     * Add the FTP logins of a backup to the account made again from it, with
     * the passwords they had, within its package. Returns what was left out.
     *
     * @param  array<string, mixed>  $settings
     * @return list<string>
     */
    public function bringBack(User $account, array $settings, User $actor): array
    {
        $domains = collect($this->loginDomains($account))->pluck('id', 'name');
        $skipped = [];

        foreach ((array) ($settings['ftp_accounts'] ?? []) as $saved) {
            if (! is_array($saved) || ! is_string($saved['name'] ?? null) || ! is_string($saved['domain'] ?? null)) {
                continue;
            }

            $what = __('The FTP account :login', ['login' => $saved['name'].'@'.$saved['domain']]).': ';
            $validator = Validator::make($saved, [
                'name' => ['required', 'string', 'max:32', 'regex:'.self::NAME_PATTERN],
                'directory' => ['present', ...FtpDirectory::rules()],
                'quota_mb' => ['nullable', 'integer', 'min:1', 'max:'.self::MAX_QUOTA_MB],
            ]);

            if ($validator->fails()) {
                $skipped[] = $what.$validator->errors()->first();

                continue;
            }

            if (! isset($domains[$saved['domain']])) {
                $skipped[] = $what.__('Its domain did not come back.');

                continue;
            }

            if (! CryptPassword::isHash($saved['password_hash'] ?? null)) {
                $skipped[] = $what.__('Its password in the backup is damaged.');

                continue;
            }

            $quota = $saved['quota_mb'] ?? null;

            try {
                $this->add($account, $saved['name'], $domains[$saved['domain']], $saved['directory'], $saved['password_hash'], $quota === null ? null : (int) $quota, $actor);
            } catch (ValidationException $exception) {
                $skipped[] = $what.collect($exception->errors())->flatten()->first();
            }
        }

        return $skipped;
    }

    /**
     * @throws ValidationException
     */
    private function add(User $account, string $name, int $domainId, string $directory, string $passwordHash, ?int $quotaMb, User $actor): FtpAccount
    {
        $this->ensureAccountIsActive($account, 'name');

        $domain = $this->accountDomain($account, $domainId);
        $login = $name.'@'.$domain->name;

        if (strlen($login) > self::MAX_LOGIN) {
            throw ValidationException::withMessages([
                'name' => __('The login may have at most :count characters.', ['count' => self::MAX_LOGIN]),
            ]);
        }

        try {
            return DB::transaction(function () use ($account, $domain, $login, $directory, $passwordHash, $quotaMb, $actor): FtpAccount {
                $this->ensureLimitIsNotReached($account, $actor);

                $ftpAccount = $account->ftpAccounts()->make(['login' => $login, 'directory' => $directory]);
                $ftpAccount->forceFill([
                    'domain_id' => $domain->id,
                    'password_hash' => $passwordHash,
                    'quota_mb' => $quotaMb,
                    'status' => FtpAccountStatus::Pending,
                ])->save();

                $this->prepareFolder($ftpAccount, $account, $actor);

                $this->audit->record('ftp_account.created', $ftpAccount, [
                    'login' => $login,
                    'directory' => $ftpAccount->displayDirectory(),
                    'quota_mb' => $quotaMb,
                ], $actor);

                return $ftpAccount;
            });
        } catch (UniqueConstraintViolationException) {
            throw ValidationException::withMessages([
                'name' => __('This name is already in use.'),
            ]);
        }
    }

    /**
     * Give the login a new password (null keeps it), folder and FTP quota
     * (null is no limit). A new folder, or one that failed before, is
     * prepared again by the agent; a new quota has the folder counted.
     *
     * @throws ValidationException
     */
    public function update(FtpAccount $ftpAccount, ?string $password, string $directory, ?int $quotaMb, User $actor): void
    {
        $account = $ftpAccount->account;

        $this->ensureAccountIsActive($account, 'directory');

        if (! $ftpAccount->status->isSettled()) {
            throw ValidationException::withMessages([
                'directory' => __('Wait until the server has finished the previous change.'),
            ]);
        }

        DB::transaction(function () use ($ftpAccount, $account, $password, $directory, $quotaMb, $actor): void {
            $changes = [];

            if ($password !== null) {
                $ftpAccount->password_hash = FtpAccount::hashPassword($password);
                $changes['password'] = 'changed';
            }

            $isQuotaChanged = $quotaMb !== $ftpAccount->quota_mb;

            if ($isQuotaChanged) {
                $ftpAccount->quota_mb = $quotaMb;
                $changes['quota_mb'] = $quotaMb;
            }

            if ($directory !== $ftpAccount->directory || $ftpAccount->status === FtpAccountStatus::Failed) {
                $ftpAccount->directory = $directory;
                $ftpAccount->status = FtpAccountStatus::Pending;
                $changes['directory'] = $ftpAccount->displayDirectory();

                $this->prepareFolder($ftpAccount, $account, $actor);
            } elseif ($isQuotaChanged && $quotaMb !== null) {
                // The login keeps signing in while its folder is counted.
                $this->prepareFolder($ftpAccount, $account, $actor);
            }

            $ftpAccount->save();

            $this->audit->record('ftp_account.updated', $ftpAccount, ['login' => $ftpAccount->login, ...$changes], $actor);
        });
    }

    /**
     * Remove the login. Its folder and files stay.
     */
    public function delete(FtpAccount $ftpAccount, User $actor): void
    {
        $this->audit->record('ftp_account.deleted', $ftpAccount, ['login' => $ftpAccount->login], $actor);

        $ftpAccount->delete();
    }

    /**
     * The domains and subdomains of the account an FTP login may be named
     * after.
     *
     * @return list<Domain>
     */
    public function loginDomains(User $account): array
    {
        return array_values($account->domains()
            ->whereIn('type', [DomainType::Domain, DomainType::Subdomain])
            ->where('status', '!=', DomainStatus::Deleting)
            ->orderBy('name')
            ->get()
            ->all());
    }

    /**
     * Queue the folder of every FTP login of an active or suspended account
     * again. Used by rayxo:rebuild.
     *
     * @return int The number of logins queued.
     */
    public function reapplyAll(?User $actor = null): int
    {
        $queued = 0;

        FtpAccount::query()
            ->with('account')
            ->whereHas('account', fn ($query) => $query->whereIn('status', [AccountStatus::Active, AccountStatus::Suspended]))
            ->orderBy('id')
            ->each(function (FtpAccount $ftpAccount) use ($actor, &$queued): void {
                $this->prepareFolder($ftpAccount, $ftpAccount->account, $actor);
                $queued++;
            });

        return $queued;
    }

    /**
     * Count again the folder of every ready login with an FTP quota, of
     * active accounts, so the quota sees files that did not come through
     * FTP and frees the room of files deleted elsewhere. Asks the agent
     * directly, folder by folder; one that fails is reported and skipped.
     * Used by rayxo:recount-ftp-quotas.
     *
     * @return array{counted: int, failed: int}
     */
    public function recountQuotas(): array
    {
        $counted = 0;
        $failed = 0;
        $folders = FtpAccount::query()
            ->toBase()
            ->join('users', 'users.id', '=', 'ftp_accounts.user_id')
            ->whereNotNull('ftp_accounts.quota_mb')
            ->where('ftp_accounts.status', FtpAccountStatus::Active)
            ->where('users.status', AccountStatus::Active)
            ->where('users.role', Role::User)
            ->distinct()
            ->orderBy('users.username')
            ->orderBy('ftp_accounts.directory')
            ->get(['users.username', 'ftp_accounts.directory']);

        foreach ($folders as $folder) {
            try {
                $this->agent->call('ftp.ensure_dir', [
                    'username' => $folder->username,
                    'directory' => $folder->directory,
                    'quota' => true,
                ], (int) config('agent.task_timeout'));
                $counted++;
            } catch (AgentException $exception) {
                report($exception);
                $failed++;
            }
        }

        return ['counted' => $counted, 'failed' => $failed];
    }

    /**
     * Have the agent make the login's folder, and count it when the login
     * has an FTP quota.
     */
    private function prepareFolder(FtpAccount $ftpAccount, User $account, ?User $actor): void
    {
        $this->tasks->dispatch('ftp.ensure_dir', [
            'username' => $account->username,
            'directory' => $ftpAccount->directory,
            ...($ftpAccount->quota_mb === null ? [] : ['quota' => true]),
        ], $account, $actor);
    }

    /**
     * @throws ValidationException
     */
    private function accountDomain(User $account, int $domainId): Domain
    {
        foreach ($this->loginDomains($account) as $domain) {
            if ($domain->id === $domainId) {
                return $domain;
            }
        }

        throw ValidationException::withMessages([
            'domain_id' => __('Choose a domain of this account.'),
        ]);
    }

    /**
     * @throws ValidationException
     */
    private function ensureAccountIsActive(User $account, string $errorKey): void
    {
        if (! $account->hasRole(Role::User) || $account->status !== AccountStatus::Active) {
            throw ValidationException::withMessages([
                $errorKey => __('FTP accounts can only be changed while the account is active.'),
            ]);
        }
    }

    /**
     * Refuse a login the account's package has no room for. The account's
     * row stays locked until the login is saved, so two requests cannot both
     * take the last free place.
     *
     * @throws ValidationException
     */
    private function ensureLimitIsNotReached(User $account, User $actor): void
    {
        $locked = User::query()->with('package')->lockForUpdate()->findOrFail($account->id);
        $limits = AccountLimits::for($locked);

        if (! $limits->isReached('ftp_accounts')) {
            return;
        }

        $replace = ['limit' => $limits->limit('ftp_accounts')];

        throw ValidationException::withMessages([
            'name' => $actor->is($account)
                ? __('Your package allows :limit FTP accounts. Remove one or ask your provider for a bigger package.', $replace)
                : __("This account's package allows :limit FTP accounts.", $replace),
        ]);
    }
}
