<?php

namespace App\Support;

use App\Enums\DomainType;
use App\Rules\CronSchedule;
use App\Rules\ValidDomain;
use App\Services\BackupService;
use Illuminate\Support\Number;
use Illuminate\Validation\ValidationException;

/**
 * A backup another panel made (cPanel or DirectAdmin), as the agent read it
 * (backup.import_inspect), and the RAYXO backup it becomes: the settings an
 * account is made from, the dumps it holds under their names here, and
 * where each part of its home goes in the home here. Each panel's class
 * reads what that panel keeps of the account; turning that into an
 * account here is the same for both. What cannot come along is noted for
 * the administrator.
 */
abstract class ForeignBackup
{
    /**
     * Folders of a home here that belong to the panel.
     */
    public const RESERVED = ['domains', 'imap', 'backups', '.rayxo-backup', '.rayxo-restore'];

    private const MAILBOX_HASH = '#^\$6\$[./0-9A-Za-z]{1,16}\$[./0-9A-Za-z]{86}$#D';

    private const DATABASE_HASH = '/^\*[0-9A-F]{40}$/D';

    private const LOCAL_PART = '/^[a-z0-9](?:[a-z0-9._+-]{0,62}[a-z0-9])?$/D';

    /**
     * How many groups of left out files, and .htaccess files changed, the
     * notes of a conversion name one by one.
     */
    private const LISTED = 20;

    /**
     * @param  array<string, string>  $files  The small files read, by their name in the backup.
     * @param  list<array{name: string, size: int}>  $dumps
     * @param  list<array{name: string, type: string, bytes: int, target: string|null}>  $home
     * @param  list<array{name: string, type: string, bytes: int, target: string|null}>  $folders  The folders of the websites of a DirectAdmin home: domains/<name> and what each holds right inside it, with what a link links to.
     * @param  list<string>  $webFolders  The folders in domains/<name>, up to three deep, that hold a home page.
     * @param  array{entries: int, bytes: int, disk: int}  $size  All the files and folders of the home, the size of its files, and about the disk space they take.
     */
    final protected function __construct(
        public readonly string $top,
        public readonly string $user,
        protected readonly array $files,
        protected readonly array $dumps,
        protected readonly array $home,
        protected readonly array $folders,
        protected readonly array $webFolders,
        public readonly array $size,
    ) {}

    /**
     * Read what the agent found in a backup of another panel.
     *
     * @param  array<string, mixed>  $inspection
     *
     * @throws ValidationException
     */
    public static function read(array $inspection): self
    {
        $files = array_filter((array) ($inspection['files'] ?? []), fn (mixed $content, mixed $name): bool => is_string($name) && is_string($content), ARRAY_FILTER_USE_BOTH);
        $class = ($inspection['kind'] ?? null) === 'directadmin' ? DirectAdminBackup::class : CpanelBackup::class;
        $user = $class::userIn($files);

        if ($user === null || ! is_string($inspection['top'] ?? null)) {
            throw ValidationException::withMessages(['backup' => __('This file is not a cPanel or DirectAdmin backup.')]);
        }

        $dumps = [];
        foreach ((array) ($inspection['databases'] ?? []) as $dump) {
            if (is_array($dump) && is_string($dump['name'] ?? null)) {
                $dumps[] = ['name' => $dump['name'], 'size' => (int) ($dump['size'] ?? 0)];
            }
        }

        $entries = function (mixed $list): array {
            $entries = [];

            foreach ((array) $list as $entry) {
                if (is_array($entry) && is_string($entry['name'] ?? null)) {
                    $target = $entry['target'] ?? null;
                    $entries[] = ['name' => $entry['name'], 'type' => (string) ($entry['type'] ?? ''), 'bytes' => (int) ($entry['bytes'] ?? 0), 'target' => is_string($target) ? $target : null];
                }
            }

            return $entries;
        };

        $webFolders = array_values(array_filter((array) ($inspection['web_folders'] ?? []), 'is_string'));
        $size = ['entries' => (int) ($inspection['entries'] ?? 0), 'bytes' => (int) ($inspection['bytes'] ?? 0), 'disk' => (int) ($inspection['disk'] ?? 0)];

        return new $class($inspection['top'], $user, $files, $dumps, $entries($inspection['home'] ?? []), $entries($inspection['folders'] ?? []), $webFolders, $size);
    }

    /**
     * The kind of backup, as the agent names it: cpanel or directadmin.
     */
    abstract public function kind(): string;

    /**
     * The panel that made the backup, as people write it.
     */
    abstract public function panel(): string;

    /**
     * The contact email address of the account in the panel.
     */
    abstract public function contactEmail(): ?string;

    /**
     * The username in the panel, from what it keeps of the account; null
     * when the files are not what that panel keeps.
     *
     * @param  array<string, string>  $files
     */
    abstract protected static function userIn(array $files): ?string;

    /**
     * The websites, with the folder each had relative to the home (null
     * for a parked domain or pointer). The main domain comes first.
     *
     * @param  list<string>  $phpVersions  The PHP versions this server has.
     * @param  array<int|string, string>  $phpOptions  The version behind each PHP option of the panel, where it has options rather than versions.
     * @param  list<string>  $notes
     * @return list<array{name: string, type: string, parent: string|null, pointer_mode: string|null, php_version: string|null, docroot: string|null, is_primary: bool}>
     *
     * @throws ValidationException
     */
    abstract protected function domains(array $phpVersions, array $phpOptions, array &$notes): array;

    /**
     * The mailboxes, with the hash of their password and their quota in
     * bytes (null: no limit).
     *
     * @return list<array{domain: string, local_part: string, hash: string, quota_bytes: int|null}>
     */
    abstract protected function mailboxEntries(): array;

    /**
     * Where the mail of a mailbox is in the home of the backup, and where
     * it goes here.
     *
     * @return array{from: string, to: string}
     */
    abstract protected function mailRule(string $domain, string $localPart): array;

    /**
     * The database users with the hash of their password (empty when it
     * cannot move) and the databases they reach, by their names there.
     *
     * @return array<string, array{hash: string, databases: list<string>}>
     */
    abstract protected function databaseLogins(): array;

    /**
     * The forwarders as the panel keeps them, local part * being the
     * catch-all of the domain.
     *
     * @param  list<string>  $notes
     * @return list<array{domain: string, local_part: string, targets: list<string>}>
     */
    abstract protected function forwarderEntries(array &$notes): array;

    /**
     * The lines of the account's crontab.
     *
     * @return list<string>
     */
    abstract protected function cronLines(): array;

    /**
     * Names at the top of the home that are the panel's own, or hold what
     * the import makes again here.
     *
     * @return list<string>
     */
    abstract protected function ownFiles(): array;

    /**
     * The home of the account on the other server.
     */
    abstract protected function homedir(): string;

    /**
     * The RAYXO backup the backup becomes for account username: its
     * manifest and settings, the dumps it holds (from the name there to the
     * name here), where the parts of the home go, and what was left out.
     *
     * @param  list<string>  $phpVersions  The PHP versions this server has.
     * @param  array<int|string, string>  $phpOptions  The version behind each PHP option of the panel, where it has options rather than versions (DirectAdmin).
     * @return array{manifest: array<string, mixed>, settings: array<string, mixed>, databases: list<array{from: string, to: string}>, rules: list<array{from: string, to: string, mail: bool}>, notes: list<string>, disk: int, website_folders: list<string>}
     *
     * @throws ValidationException
     */
    public function plan(string $username, array $phpVersions, array $phpOptions = []): array
    {
        $notes = [];
        $domains = $this->domains($phpVersions, $phpOptions, $notes);
        $mailDomains = array_column(array_filter($domains, fn (array $domain): bool => $domain['type'] === DomainType::Domain->value), 'name');
        [$rules, $docroots, $roots] = $this->websiteRules($domains, $username, $notes);
        $databases = $this->databases($username, $notes);
        $mailboxes = $this->mailboxes($mailDomains, $notes);

        foreach ($mailboxes as $mailbox) {
            $rules[] = [...$this->mailRule($mailbox['domain'], $mailbox['local_part']), 'mail' => true];
        }

        $rules = [...$rules, ...$this->homeRules(array_column($rules, 'from'), $notes)];
        $users = $this->databaseUsers($username, $databases, $notes);
        $forwarders = $this->forwarders($mailDomains, $notes);
        $cronJobs = $this->cronJobs($username, $docroots, $notes);
        $notes[] = self::note('DNS zones are made new here: records added by hand in the old panel (such as MX or TXT) must be added again.');

        return [
            'manifest' => [
                'format' => BackupService::FORMAT,
                'panel' => 'RAYXO',
                'source' => $this->panel(),
                'username' => $username,
                'created_at' => now()->toIso8601String(),
                'files' => true,
                'email' => true,
                'databases' => array_column($databases, 'to'),
            ],
            'settings' => [
                'format' => BackupService::FORMAT,
                'account' => ['name' => $this->user, 'email' => $this->contactEmail(), 'password_hash' => null, 'package' => null, 'owner' => null],
                'domains' => array_map(fn (array $domain): array => [
                    'name' => $domain['name'],
                    'type' => $domain['type'],
                    'parent' => $domain['parent'],
                    'pointer_mode' => $domain['pointer_mode'],
                    'php_version' => $domain['php_version'],
                    'document_root' => $roots[$domain['name']] ?? null,
                    'is_primary' => $domain['is_primary'],
                ], $domains),
                // The zones are made new here, which a note above says.
                'dns' => null,
                // None are read from the other panel.
                'web_settings' => null,
                'databases' => array_column($databases, 'to'),
                'database_users' => $users,
                'mailboxes' => $mailboxes,
                'forwarders' => $forwarders,
                'cron_jobs' => $cronJobs,
            ],
            'databases' => $databases,
            'rules' => $rules,
            'notes' => $notes,
            'disk' => $this->diskNeeded($rules, $databases),
            'website_folders' => array_values(array_map(
                fn (array $domain): string => $roots[$domain['name']] ?? 'domains/'.$domain['name'].'/public_html',
                array_filter($domains, fn (array $domain): bool => $domain['type'] !== DomainType::Pointer->value),
            )),
        ];
    }

    /**
     * Notes added to the plan's once the backup is converted, from what the
     * agent says it left out or changed (backup.import_convert): every group
     * of files of the home that no website, mailbox or folder of the import
     * took, the largest first; in one note, what was left out on purpose;
     * entries whose names could lead out of the home (quoted by the agent,
     * so odd bytes are safe to show); hard links copied as files of their
     * own; and the .htaccess files whose PHP settings moved to .user.ini,
     * or whose folder now refuses PHP files (engine off), with a word when
     * one is above every website folder: PHP reads .user.ini only from the
     * folder a website is served from down.
     *
     * @param  array<string, mixed>  $converted  The agent's backup.import_convert result.
     * @param  list<string>  $websiteFolders  The folders the websites are served from here, relative to the home.
     * @return list<string>
     */
    public function conversionNotes(array $converted, array $websiteFolders = []): array
    {
        $notes = [];
        $refused = (int) ($converted['refused'] ?? 0);

        if ($refused > 0) {
            $names = array_values(array_filter((array) ($converted['refused_names'] ?? []), 'is_string'));
            $list = implode(', ', array_slice($names, 0, 5)).($refused > 5 ? ', …' : '');
            $notes[] = self::note('Some files of the home were left out because their names cannot be used here: :names.', ['names' => $list]);
        }

        $groups = array_values(array_filter((array) ($converted['left_out'] ?? []), fn (mixed $group): bool => is_array($group) && is_string($group['reason'] ?? null)));
        $omitted = array_values(array_filter($groups, fn (array $group): bool => $group['reason'] === 'omitted'));
        $unexpected = array_values(array_filter($groups, fn (array $group): bool => ! in_array($group['reason'], ['omitted', 'cache'], true)));

        foreach (array_slice($unexpected, 0, self::LISTED) as $group) {
            $replace = [
                'path' => (string) ($group['path'] ?? '') !== '' ? (string) $group['path'] : __('other files'),
                'size' => Number::fileSize((int) ($group['bytes'] ?? 0), maxPrecision: 1),
                'count' => (int) ($group['entries'] ?? 0),
            ];

            $notes[] = match ($group['reason']) {
                'type' => self::note(':path: :count entries are left out because they are not files, folders or links (such as devices or pipes).', $replace),
                'link' => self::note(':path: :count hard links are left out because the files they link to are not in the backup.', $replace),
                'link-limit' => self::note(':path: :count hard links are left out because the backup holds more hard links than one import copies: copy these files again by hand.', $replace),
                'name' => self::note(':path is left out (:size in :count files): its place here is a folder of the panel.', $replace),
                default => self::note(':path is left out (:size in :count files): no website, mailbox or folder of the import takes it.', $replace),
            };
        }

        if (count($unexpected) > self::LISTED) {
            $rest = array_slice($unexpected, self::LISTED);
            $notes[] = self::note('More files are left out: :size in :count files.', [
                'size' => Number::fileSize(array_sum(array_map(fn (array $group): int => (int) ($group['bytes'] ?? 0), $rest)), maxPrecision: 1),
                'count' => array_sum(array_map(fn (array $group): int => (int) ($group['entries'] ?? 0), $rest)),
            ]);
        }

        if ($omitted !== []) {
            $paths = array_map(fn (array $group): string => (string) ($group['path'] ?? '') !== '' ? (string) $group['path'] : __('other files'), $omitted);
            $notes[] = self::note('Left out on purpose, as the old panel\'s own files or the mail of what is not made here: :paths (:size in :count files).', [
                'paths' => implode(', ', array_slice($paths, 0, 8)).(count($paths) > 8 ? ', …' : ''),
                'size' => Number::fileSize(array_sum(array_map(fn (array $group): int => (int) ($group['bytes'] ?? 0), $omitted)), maxPrecision: 1),
                'count' => array_sum(array_map(fn (array $group): int => (int) ($group['entries'] ?? 0), $omitted)),
            ]);
        }

        if (($links = (int) ($converted['links'] ?? 0)) > 0) {
            $notes[] = self::note('Hard links copied as files of their own: :count (:size).', ['count' => $links, 'size' => Number::fileSize((int) ($converted['link_bytes'] ?? 0), maxPrecision: 1)]);
        }

        $changes = array_values(array_filter((array) ($converted['htaccess'] ?? []), fn (mixed $change): bool => is_array($change) && is_string($change['path'] ?? null)));

        foreach (array_slice($changes, 0, self::LISTED) as $change) {
            $moved = array_values(array_filter((array) ($change['moved'] ?? []), 'is_string'));
            $guarded = array_values(array_filter((array) ($change['guarded'] ?? []), 'is_string'));
            $folder = dirname($change['path']);
            $served = collect($websiteFolders)->contains(fn (string $root): bool => $folder === $root || str_starts_with($folder, $root.'/'));

            if (($change['php_off'] ?? false) === true) {
                $notes[] = self::note(':path turned PHP off in its folder (engine off), which PHP-FPM cannot do for a folder: PHP files there are refused instead.', ['path' => $change['path']]);
            }

            if ($moved !== [] && ($served || $websiteFolders === [])) {
                $notes[] = self::note('PHP settings of :path moved to .user.ini in its folder, because PHP-FPM ignores php_value and php_flag in .htaccess: :settings.', ['path' => $change['path'], 'settings' => implode(', ', $moved)]);
            } elseif ($moved !== []) {
                $notes[] = self::note('PHP settings of :path moved to .user.ini in its folder, but that folder is above every website folder, where PHP-FPM does not read it: set them again in the PHP settings of the website: :settings.', ['path' => $change['path'], 'settings' => implode(', ', $moved)]);
            }

            if ($guarded !== []) {
                $notes[] = self::note('PHP settings of :path that cannot move to .user.ini now only apply with mod_php, which this server does not run: :settings. Set them again in the PHP settings of the website.', ['path' => $change['path'], 'settings' => implode(', ', $guarded)]);
            }
        }

        if (($changed = (int) ($converted['htaccess_count'] ?? 0)) > count($changes) || count($changes) > self::LISTED) {
            $notes[] = self::note('.htaccess files whose PHP settings moved to .user.ini: :count in all.', ['count' => max($changed, count($changes))]);
        }

        return $notes;
    }

    /**
     * The size of the dumps of the databases in bytes: those named (by
     * their name in the backup), or all of them.
     *
     * @param  list<string>|null  $databases
     */
    public function dumpBytes(?array $databases = null): int
    {
        $dumps = array_filter($this->dumps, fn (array $dump): bool => $databases === null || in_array($dump['name'], $databases, true));

        return array_sum(array_column($dumps, 'size'));
    }

    /**
     * What the old panel counted for the account (disk space in MB, files
     * and folders), when its backup says.
     *
     * @return array{disk_mb: float, files: int}|null
     */
    public function usage(): ?array
    {
        return null;
    }

    /**
     * About the disk space the account needs here, in bytes, before the
     * backup is converted: what the files of the home take, less the
     * folders the rules leave out whole, and the dumps of the databases
     * that come along, which a restore unpacks in the home before it loads
     * them.
     *
     * @param  list<array{from: string, to: string, mail: bool}>  $rules
     * @param  list<array{from: string, to: string}>  $databases
     */
    private function diskNeeded(array $rules, array $databases): int
    {
        $sizes = array_column([...$this->home, ...$this->folders], 'bytes', 'name');
        $omitted = 0;

        foreach ($rules as $rule) {
            $inside = array_filter($rules, fn (array $other): bool => str_starts_with($other['from'], $rule['from'].'/'));

            if ($rule['to'] === '' && $inside === []) {
                $omitted += $sizes[$rule['from']] ?? 0;
            }
        }

        return max(0, $this->size['disk'] - $omitted) + $this->dumpBytes(array_column($databases, 'from'));
    }

    /**
     * Where the folder of each website goes: here into
     * domains/<name>/public_html, as no other panel lays its websites out
     * as this one does. A folder two websites share goes to the first.
     * Returns the rules, each folder's full path then and now (for cron
     * jobs), and the folder each website is served from when it is not its
     * own (none here).
     *
     * @param  list<array{name: string, type: string, docroot: string|null}>  $domains
     * @param  list<string>  $notes
     * @return array{0: list<array{from: string, to: string, mail: bool}>, 1: array<string, string>, 2: array<string, string>}
     */
    protected function websiteRules(array $domains, string $username, array &$notes): array
    {
        $rules = [];
        $docroots = [];

        foreach ($domains as $domain) {
            if ($domain['docroot'] === null) {
                continue;
            }

            if (isset($docroots[$domain['docroot']])) {
                $notes[] = self::note(':domain shared its folder with another website; its files went to that one.', ['domain' => $domain['name']]);

                continue;
            }

            $docroots[$domain['docroot']] = '/home/'.$username.'/domains/'.$domain['name'].'/public_html';
            $rules[] = ['from' => $domain['docroot'], 'to' => 'domains/'.$domain['name'].'/public_html', 'mail' => false];
        }

        return [$rules, $docroots, []];
    }

    /**
     * The other files and folders at the top of the home stay where they
     * are, but for the panel's own and those of the panel here, which are
     * left out on purpose.
     *
     * @param  list<string>  $taken  Paths other rules move.
     * @param  list<string>  $notes
     * @return list<array{from: string, to: string, mail: bool}>
     */
    private function homeRules(array $taken, array &$notes): array
    {
        $rules = [];

        foreach ($this->home as $entry) {
            $name = $entry['name'];
            $omit = ['from' => $name, 'to' => '', 'mail' => false];

            if (in_array($name, $taken, true)) {
                continue;
            }

            if (in_array($name, $this->ownFiles(), true)) {
                $rules[] = $omit;

                continue;
            }

            if (in_array($name, self::RESERVED, true)) {
                $notes[] = self::note('The folder :name of the old home is left out: the panel uses that name.', ['name' => $name]);
                $rules[] = $omit;

                continue;
            }

            if ($name === '.ssh') {
                $notes[] = self::note('SSH keys (.ssh) are left out: add them again in the panel.');
                $rules[] = $omit;

                continue;
            }

            $rules[] = ['from' => $name, 'to' => $name, 'mail' => false];
        }

        return $rules;
    }

    /**
     * The databases with a dump, named for the account here.
     *
     * @param  list<string>  $notes
     * @return list<array{from: string, to: string}>
     */
    private function databases(string $username, array &$notes): array
    {
        $databases = [];

        foreach ($this->dumps as $dump) {
            $to = $this->renamed($dump['name'], $username);

            if ($to === null || strlen($to) > DatabaseNames::MAX_DATABASE) {
                $notes[] = self::note('Database :name is left out: its name does not fit here.', ['name' => $dump['name']]);

                continue;
            }

            if ($to !== $dump['name']) {
                $notes[] = self::note('Database :from is now :to.', ['from' => $dump['name'], 'to' => $to]);
            }

            $databases[] = ['from' => $dump['name'], 'to' => $to];
        }

        return $databases;
    }

    /**
     * The database users, with their passwords and the databases they had.
     * The account's own MySQL login there has no counterpart here.
     *
     * @param  list<array{from: string, to: string}>  $databases
     * @param  list<string>  $notes
     * @return list<array{name: string, password_hash: string, databases: list<string>}>
     */
    private function databaseUsers(string $username, array $databases, array &$notes): array
    {
        $names = array_column($databases, 'to', 'from');
        $users = [];

        foreach ($this->databaseLogins() as $user => $login) {
            $user = (string) $user;
            $access = array_values(array_unique(array_filter(array_map(fn (string $database): ?string => $names[$database] ?? null, $login['databases']))));

            if ($user === $this->user) {
                if ($access !== []) {
                    $notes[] = self::note('The :panel login :name to MySQL is not moved: websites that sign in with it need another database user.', ['panel' => $this->panel(), 'name' => $user]);
                }

                continue;
            }

            $to = $this->renamed($user, $username);

            if ($to === null || strlen($to) > DatabaseNames::MAX_USER) {
                $notes[] = self::note('Database user :name is left out: its name does not fit here.', ['name' => $user]);

                continue;
            }

            if (preg_match(self::DATABASE_HASH, $login['hash']) !== 1) {
                $notes[] = self::note('Database user :name is left out: its password cannot be moved; make it again.', ['name' => $user]);

                continue;
            }

            if ($to !== $user) {
                $notes[] = self::note('Database user :from is now :to.', ['from' => $user, 'to' => $to]);
            }

            $users[] = ['name' => $to, 'password_hash' => $login['hash'], 'databases' => $access];
        }

        return $users;
    }

    /**
     * The mailboxes that can be made here, with their passwords. Mail here
     * belongs to domains, not to subdomains or parked domains.
     *
     * @param  list<string>  $mailDomains
     * @param  list<string>  $notes
     * @return list<array{domain: string, local_part: string, password_hash: string, quota_mb: int|null}>
     */
    private function mailboxes(array $mailDomains, array &$notes): array
    {
        $mailboxes = [];

        foreach ($this->mailboxEntries() as $entry) {
            $address = $entry['local_part'].'@'.$entry['domain'];

            if (! in_array($entry['domain'], $mailDomains, true)) {
                $notes[] = self::note('Mailbox :address is left out: mail here is for domains, not subdomains or parked domains.', ['address' => $address]);
            } elseif (preg_match(self::LOCAL_PART, $entry['local_part']) !== 1) {
                $notes[] = self::note('Mailbox :address is left out: its name does not fit here.', ['address' => $address]);
            } elseif (preg_match(self::MAILBOX_HASH, $entry['hash']) !== 1) {
                $notes[] = self::note('Mailbox :address is left out: its password cannot be moved; make it again.', ['address' => $address]);
            } else {
                $quota = $entry['quota_bytes'] !== null && $entry['quota_bytes'] > 0 ? (int) ceil($entry['quota_bytes'] / 1048576) : null;
                $mailboxes[] = ['domain' => $entry['domain'], 'local_part' => $entry['local_part'], 'password_hash' => $entry['hash'], 'quota_mb' => $quota];
            }
        }

        return $mailboxes;
    }

    /**
     * The forwarders of the account's domains that forward to addresses.
     * Pipes to programs, files and the account's own mailbox there have no
     * counterpart here.
     *
     * @param  list<string>  $mailDomains
     * @param  list<string>  $notes
     * @return list<array{domain: string, local_part: string, destinations: list<string>}>
     */
    private function forwarders(array $mailDomains, array &$notes): array
    {
        $forwarders = [];

        foreach ($this->forwarderEntries($notes) as $entry) {
            $domain = $entry['domain'];
            $address = $entry['local_part'].'@'.$domain;
            $destinations = [];
            $others = [];

            foreach ($entry['targets'] as $target) {
                $target = trim($target, " \t\"'");

                if ($target === '' || $target === $this->user || str_starts_with($target, ':fail:') || str_starts_with($target, ':blackhole:')) {
                    continue;
                }

                if (MailAddress::isValid(strtolower($target))) {
                    $destinations[] = strtolower($target);
                } else {
                    $others[] = $target;
                }
            }

            if ($destinations === [] && $others === []) {
                continue;
            }

            if ($entry['local_part'] === '*') {
                $notes[] = self::note('The catch-all of :domain is left out: set it again in the panel.', ['domain' => $domain]);

                continue;
            }

            if (! in_array($domain, $mailDomains, true)) {
                $notes[] = self::note('Forwarder :address is left out: mail here is for domains, not subdomains or parked domains.', ['address' => $address]);

                continue;
            }

            if ($others !== []) {
                $notes[] = self::note('Forwarder :address loses :targets: only forwarding to addresses comes along.', ['address' => $address, 'targets' => implode(', ', $others)]);
            }

            if ($destinations !== []) {
                $forwarders[] = ['domain' => $domain, 'local_part' => $entry['local_part'], 'destinations' => array_values(array_unique($destinations))];
            }
        }

        return $forwarders;
    }

    /**
     * The cron jobs, with the paths of the old home made those here: the
     * home, the folders of the websites and the old panel's PHP.
     *
     * @param  array<string, string>  $docroots  Folder in the old home => its full path here.
     * @param  list<string>  $notes
     * @return list<array{schedule: string, command: string, description: string, enabled: bool}>
     */
    private function cronJobs(string $username, array $docroots, array &$notes): array
    {
        $jobs = [];
        $changed = 0;
        $home = $this->homedir();
        uksort($docroots, fn (string $a, string $b): int => strlen($b) <=> strlen($a));

        foreach ($this->cronLines() as $line) {
            $line = trim($line);

            if ($line === '' || str_starts_with($line, '#') || preg_match('/^[A-Za-z_][A-Za-z0-9_]*\s*=/', $line) === 1) {
                continue;
            }

            $special = str_starts_with($line, '@');
            $parts = preg_split('/\s+/', $line, $special ? 2 : 6) ?: [];

            if (count($parts) !== ($special ? 2 : 6)) {
                continue;
            }

            $command = (string) array_pop($parts);
            $schedule = implode(' ', $parts);

            if ($special && ! in_array(strtolower($schedule), CronSchedule::SPECIALS, true)) {
                $notes[] = self::note('Cron job ":command" is left out: its schedule :schedule does not exist here.', ['command' => $command, 'schedule' => $schedule]);

                continue;
            }

            $moved = $command;

            foreach ($docroots as $old => $new) {
                $moved = (string) preg_replace('#'.preg_quote($home.'/'.$old, '#').'(?=[/\s\'";|&>]|$)#', $new, $moved);
            }

            $moved = (string) preg_replace('#'.preg_quote($home, '#').'(?=[/\s\'";|&>]|$)#', '/home/'.$username, $moved);
            $moved = (string) preg_replace('#(?<![\w/.-])(?:/usr/local/bin/ea-php\d+|/opt/cpanel/ea-php\d+/root/usr/bin/php(?:-cgi)?|/usr/local/php\d+/bin/php(?:-cli)?|/usr/local/bin/php)(?=\s|$)#', 'php', $moved);

            if ($moved !== $command) {
                $changed++;
            }

            $jobs[] = ['schedule' => $schedule, 'command' => $moved, 'description' => $this->panel(), 'enabled' => true];
        }

        if ($changed > 0) {
            $notes[] = self::note('Cron jobs changed to use the folders here: :count.', ['count' => $changed]);
        }

        return $jobs;
    }

    /**
     * Name, which there starts with the username of the account, for
     * account username here. Null when it holds what names here cannot.
     */
    private function renamed(string $name, string $username): ?string
    {
        $rest = strtolower(str_starts_with($name, $this->user.'_') ? substr($name, strlen($this->user) + 1) : $name);

        return preg_match('/^[a-z0-9_]+$/D', $rest) === 1 ? $username.'_'.$rest : null;
    }

    /**
     * Whether domain is a domain name, noting it when it is not.
     *
     * @param  list<string>  $notes
     */
    protected function wellFormed(string $domain, array &$notes): bool
    {
        if (ValidDomain::isWellFormed($domain)) {
            return true;
        }

        $notes[] = self::note(':domain is left out: it is not a valid domain name.', ['domain' => $domain]);

        return false;
    }

    /**
     * Lines of key=value, as both panels keep settings.
     *
     * @return array<string, string>
     */
    protected static function keyValues(string $text): array
    {
        $values = [];

        foreach (preg_split('/\R/', $text) ?: [] as $line) {
            if (preg_match('/^([A-Za-z0-9_.-]+)=(.*)$/D', $line, $matches) === 1) {
                $values[$matches[1]] = trim($matches[2]);
            }
        }

        return $values;
    }

    /**
     * The lines of text, without empty ones.
     *
     * @return list<string>
     */
    protected static function lines(string $text): array
    {
        return array_values(array_filter(array_map('trim', preg_split('/\R/', $text) ?: []), fn (string $line): bool => $line !== ''));
    }

    /**
     * A note for the administrator, in their language.
     *
     * @param  array<string, string|int>  $replace
     */
    protected static function note(string $key, array $replace = []): string
    {
        $text = __($key, $replace);

        return is_string($text) ? $text : $key;
    }
}
