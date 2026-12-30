<?php

namespace App\Services;

use App\Enums\AccountStatus;
use App\Enums\Role;
use App\Enums\TaskStatus;
use App\Models\SshKey;
use App\Models\Task;
use App\Models\User;
use App\Support\AccountLimits;
use App\Support\SshPublicKey;
use Illuminate\Database\Eloquent\Builder;
use Illuminate\Support\Facades\DB;
use Illuminate\Validation\ValidationException;
use InvalidArgumentException;

/**
 * SSH for hosting accounts. Every account has SFTP; an account whose
 * package allows SSH may turn on a shell, which the agent runs in a jail of
 * the account's own (account.set_ssh). The public keys an account adds go to
 * its ~/.ssh/authorized_keys (account.ssh_keys) and work for both. It logs
 * in with its SFTP password or one of the keys.
 */
class SshService
{
    /**
     * How many keys an account may add, as the agent allows.
     */
    public const MAX_KEYS = 20;

    public function __construct(
        private TaskDispatcher $tasks,
        private AuditLogger $audit,
    ) {}

    /**
     * Turn SSH on or off for the account. Turning it on needs a package
     * that includes SSH.
     *
     * @throws ValidationException
     */
    public function setEnabled(User $account, bool $enabled, User $actor): void
    {
        $this->ensureActive($account, 'enabled');

        if ($enabled && ! AccountLimits::for($account)->allowsSsh()) {
            throw ValidationException::withMessages(['enabled' => __('SSH is not included in your package.')]);
        }

        if ($account->ssh_enabled === $enabled) {
            return;
        }

        DB::transaction(function () use ($account, $enabled, $actor): void {
            $account->forceFill(['ssh_enabled' => $enabled])->save();

            $this->sync($account, $actor);

            $this->audit->record($enabled ? 'account.ssh_enabled' : 'account.ssh_disabled', $account, [
                'username' => $account->username,
            ], $actor);
        });
    }

    /**
     * Whether the account has a shell now: it turned SSH on, its package
     * allows it and it is active.
     */
    public function isActive(User $account): bool
    {
        return $account->hasRole(Role::User)
            && $account->status === AccountStatus::Active
            && $account->ssh_enabled
            && AccountLimits::for($account)->allowsSsh();
    }

    /**
     * Queue the account's SSH access as it should be now.
     */
    public function sync(User $account, ?User $actor): void
    {
        $this->tasks->dispatch('account.set_ssh', [
            'username' => $account->username,
            'enabled' => $this->isActive($account),
        ], $account, $actor);
    }

    /**
     * Queue again the SSH access of the accounts the query selects that
     * turned SSH on, after whether they may have it could have changed
     * (their package or their reseller's package). Suspended accounts have
     * no shell, and get theirs back when they are unsuspended.
     *
     * @param  Builder<User>  $accounts
     */
    public function reapply(Builder $accounts, ?User $actor): void
    {
        $accounts->clone()
            ->where('role', Role::User)
            ->where('ssh_enabled', true)
            ->where('status', AccountStatus::Active)
            ->with(['package', 'owner.resellerPackage'])
            ->each(fn (User $account) => $this->sync($account, $actor));
    }

    /**
     * Add a public key to the account.
     *
     * @throws ValidationException
     */
    public function addKey(User $account, string $name, string $publicKey, User $actor): SshKey
    {
        $this->ensureActive($account, 'public_key');

        try {
            $key = SshPublicKey::parse($publicKey);
        } catch (InvalidArgumentException $exception) {
            throw ValidationException::withMessages(['public_key' => $exception->getMessage()]);
        }

        return DB::transaction(function () use ($account, $name, $key, $actor): SshKey {
            // Locks the account, so two keys added at once both count.
            User::query()->whereKey($account->id)->lockForUpdate()->first();

            if ($account->sshKeys()->where('fingerprint', $key->fingerprint())->exists()) {
                throw ValidationException::withMessages(['public_key' => __('This key is added already.')]);
            }

            if ($account->sshKeys()->count() >= self::MAX_KEYS) {
                throw ValidationException::withMessages(['public_key' => __('An account may have at most :max keys.', ['max' => self::MAX_KEYS])]);
            }

            $sshKey = $account->sshKeys()->create([
                'name' => $name,
                'public_key' => $key->line(),
                'fingerprint' => $key->fingerprint(),
            ]);

            $this->syncKeys($account, $actor);

            $this->audit->record('ssh_key.added', $sshKey, [
                'username' => $account->username,
                'name' => $name,
                'fingerprint' => $key->fingerprint(),
            ], $actor);

            return $sshKey;
        });
    }

    /**
     * Remove a key from the account; it no longer logs in once the agent
     * has written the account's keys again.
     *
     * @throws ValidationException
     */
    public function removeKey(SshKey $sshKey, User $actor): void
    {
        $account = $sshKey->account;

        $this->ensureActive($account, 'public_key');

        DB::transaction(function () use ($account, $sshKey, $actor): void {
            $sshKey->delete();

            $this->syncKeys($account, $actor);

            $this->audit->record('ssh_key.removed', $sshKey, [
                'username' => $account->username,
                'name' => $sshKey->name,
                'fingerprint' => $sshKey->fingerprint,
            ], $actor);
        });
    }

    /**
     * The SSH access and the keys of the account, for a backup, and whether
     * it had an SFTP password: only the server has that one.
     *
     * @return array{enabled: bool, sftp_password: bool, keys: list<array{name: string, public_key: string}>}
     */
    public function backupSettings(User $account): array
    {
        return [
            'enabled' => $account->ssh_enabled,
            'sftp_password' => $account->sftp_password_set_at !== null,
            'keys' => array_values($account->sshKeys()->orderBy('id')->get()->map(fn (SshKey $key): array => [
                'name' => $key->name,
                'public_key' => $key->public_key,
            ])->all()),
        ];
    }

    /**
     * Give an account made again from a backup its keys, and the shell it
     * had turned on, which it gets once its package includes SSH. Returns
     * what was left out.
     *
     * @param  array<string, mixed>  $settings
     * @return list<string>
     */
    public function bringBack(User $account, array $settings, User $actor): array
    {
        $saved = $settings['ssh'] ?? null;

        if (! is_array($saved)) {
            return [];
        }

        $skipped = [];
        $keys = [];

        foreach (is_array($saved['keys'] ?? null) ? $saved['keys'] : [] as $entry) {
            if (! is_array($entry) || ! is_string($entry['name'] ?? null) || ! is_string($entry['public_key'] ?? null)) {
                continue;
            }

            $name = mb_substr(mb_scrub($entry['name']), 0, 100);
            $what = __('The SSH key “:name”', ['name' => $name]).': ';

            try {
                $key = SshPublicKey::parse($entry['public_key']);
            } catch (InvalidArgumentException $exception) {
                $skipped[] = $what.$exception->getMessage();

                continue;
            }

            if (isset($keys[$key->fingerprint()])) {
                continue;
            }

            if (count($keys) >= self::MAX_KEYS) {
                $skipped[] = $what.__('An account may have at most :max keys.', ['max' => self::MAX_KEYS]);

                continue;
            }

            $keys[$key->fingerprint()] = ['name' => $name, 'public_key' => $key->line(), 'fingerprint' => $key->fingerprint()];
        }

        DB::transaction(function () use ($account, $saved, $keys, $actor): void {
            foreach ($keys as $key) {
                $this->audit->record('ssh_key.added', $account->sshKeys()->create($key), [
                    'username' => $account->username,
                    'name' => $key['name'],
                    'fingerprint' => $key['fingerprint'],
                ], $actor);
            }

            if ($keys !== []) {
                $this->syncKeys($account, $actor);
            }

            if (($saved['enabled'] ?? false) === true && ! $account->ssh_enabled) {
                $account->forceFill(['ssh_enabled' => true])->save();

                $this->sync($account, $actor);

                $this->audit->record('account.ssh_enabled', $account, ['username' => $account->username], $actor);
            }
        });

        if (($saved['sftp_password'] ?? false) === true) {
            $skipped[] = __('The SFTP password is not in the backup. Set a new one on the FTP page.');
        }

        return $skipped;
    }

    /**
     * Write the keys of the account again after a restore put back its files,
     * and with them ~/.ssh/authorized_keys as it was: a key removed since must
     * not sign in again, and one added since must keep working.
     */
    public function syncRestoredKeys(User $account, ?User $actor): void
    {
        $this->syncKeys($account, $actor);
    }

    /**
     * Where the account's latest SSH change stands: whether the agent is
     * still applying it, and the error when it failed.
     *
     * @return array{pending: bool, error: string|null}
     */
    public function syncState(User $account): array
    {
        $task = Task::query()
            ->where('user_id', $account->id)
            ->whereIn('action', ['account.set_ssh', 'account.ssh_keys'])
            ->latest('created_at')
            ->latest('id')
            ->first();

        return [
            'pending' => in_array($task?->status, [TaskStatus::Queued, TaskStatus::Running], true),
            'error' => $task?->status === TaskStatus::Failed ? ($task->error ?? '') : null,
        ];
    }

    /**
     * Queue writing every key of the account to its authorized_keys.
     */
    private function syncKeys(User $account, ?User $actor): void
    {
        $this->tasks->dispatch('account.ssh_keys', [
            'username' => $account->username,
            'keys' => $account->sshKeys()->orderBy('id')->pluck('public_key')->all(),
        ], $account, $actor);
    }

    /**
     * @throws ValidationException
     */
    private function ensureActive(User $account, string $field): void
    {
        if (! $account->hasRole(Role::User) || $account->status !== AccountStatus::Active) {
            throw ValidationException::withMessages([
                $field => __('SSH can only be changed while the account is active.'),
            ]);
        }
    }
}
