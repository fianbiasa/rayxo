<?php

namespace App\Support;

use App\Enums\DomainType;
use App\Enums\PointerMode;
use App\Rules\DocumentRoot;
use Illuminate\Validation\ValidationException;

/**
 * A DirectAdmin backup (user.<creator>.<user>.tar.zst from Admin Backup, or
 * the one an account makes of itself) as an import reads it: the account
 * in backup/user.conf, its cron jobs in crontab.conf, the users of each
 * database in <database>.conf, and per domain its domain.conf, pointers,
 * subdomains and email/ (passwd, quota, aliases, email.conf).
 *
 * DirectAdmin lays websites and mail out as here, domains/<name>/public_html
 * and imap/<domain>/<mailbox>/Maildir, so domains/ comes over as it is, with
 * what each website holds beside its public_html (often the app it runs),
 * and each website is served from the folder DirectAdmin served it from: a
 * subdomain from its folder in its domain's public_html, or wherever its
 * docroot override says; a domain without public_html from the one folder
 * of it that holds a home page. Only DirectAdmin's own logs and statistics
 * stay behind.
 */
final class DirectAdminBackup extends ForeignBackup
{
    /**
     * Folders DirectAdmin keeps in the folder of each website for itself:
     * its logs and statistics, which the panel here keeps elsewhere.
     */
    private const WEBSITE_OWN_FOLDERS = ['logs', 'stats'];

    /**
     * Folders of a website that hold no website of their own: those of
     * DirectAdmin, its folder for HTTPS, anonymous FTP and the passwords
     * of protected folders.
     */
    private const NOT_WEBSITES = ['logs', 'stats', 'private_html', 'public_ftp', '.htpasswd'];

    /**
     * Links in the place of a website's own folder that the panel cannot
     * serve: they are left out, so the website gets a folder there again.
     *
     * @var list<string>
     */
    private array $unservedLinks = [];

    /**
     * Names at the top of a DirectAdmin home that are its own, or hold what
     * the import makes again here: the account's own mailbox, PHP's mail
     * log, SpamAssassin's settings, the link to the main website, and the
     * websites and mail, which rules of their own move.
     */
    public const DIRECTADMIN_FILES = ['Maildir', '.php', '.spamassassin', '.trash', 'tmp', '.cache', 'public_html', 'domains', 'imap'];

    public function kind(): string
    {
        return 'directadmin';
    }

    public function panel(): string
    {
        return 'DirectAdmin';
    }

    public function contactEmail(): ?string
    {
        $email = strtolower(trim(explode(',', $this->userConf()['email'] ?? '')[0]));

        return filter_var($email, FILTER_VALIDATE_EMAIL) !== false ? $email : null;
    }

    /**
     * What DirectAdmin counted for the account in backup/user.usage: its
     * disk space in MB (quota) and its files and folders (inode).
     *
     * @return array{disk_mb: float, files: int}|null
     */
    public function usage(): ?array
    {
        $usage = self::keyValues($this->files['backup/user.usage'] ?? '');

        if (! is_numeric($usage['quota'] ?? null) || ! ctype_digit($usage['inode'] ?? '')) {
            return null;
        }

        return ['disk_mb' => (float) $usage['quota'], 'files' => (int) $usage['inode']];
    }

    /**
     * @param  array<string, string>  $files
     */
    protected static function userIn(array $files): ?string
    {
        $user = self::keyValues($files['backup/user.conf'] ?? '')['username'] ?? '';

        return preg_match('/^[a-z0-9][a-z0-9._-]{0,63}$/D', $user) === 1 ? $user : null;
    }

    /**
     * The domains, then the subdomains and pointers of each. DirectAdmin
     * names the PHP of each as an option of the server (php1_select); the
     * version behind an option is the administrator's to say.
     *
     * @param  list<string>  $phpVersions
     * @param  array<int|string, string>  $phpOptions  The version behind each PHP option of the DirectAdmin server.
     * @param  list<string>  $notes
     * @return list<array{name: string, type: string, parent: string|null, pointer_mode: string|null, php_version: string|null, docroot: string|null, is_primary: bool}>
     *
     * @throws ValidationException
     */
    protected function domains(array $phpVersions, array $phpOptions, array &$notes): array
    {
        $names = [];

        foreach (array_keys($this->files) as $name) {
            if (preg_match('#^backup/([^/]+)/domain\.conf$#D', $name, $matches) === 1) {
                $names[] = strtolower($matches[1]);
            }
        }

        $main = strtolower($this->userConf()['domain'] ?? '');

        if (! in_array($main, $names, true)) {
            $main = collect($names)->first(fn (string $name): bool => ($this->settingsOf($name)['defaultdomain'] ?? '') === 'yes') ?? '';
        }

        if ($main === '' || ! $this->wellFormed($main, $notes)) {
            throw ValidationException::withMessages(['backup' => __('The backup names no main domain.')]);
        }

        sort($names);
        $ordered = [$main];

        foreach ($names as $name) {
            if ($name !== $main && $this->wellFormed($name, $notes)) {
                $ordered[] = $name;
            }
        }

        $versions = [];

        foreach ($ordered as $name) {
            $versions[$name] = $this->phpVersionOf($name, ($this->settingsOf($name)['php1_select'] ?? '') ?: '1', $phpVersions, $phpOptions, $notes);
        }

        $children = [];

        foreach ($ordered as $name) {
            $children = [...$children, ...$this->subdomainsOf($name, $versions[$name], $phpVersions, $phpOptions, $notes), ...$this->pointersOf($name, $notes)];
        }

        $taken = array_values(array_filter(array_column($children, 'docroot')));
        $domains = [];

        foreach ($ordered as $name) {
            $domains[] = ['name' => $name, 'type' => DomainType::Domain->value, 'parent' => null, 'pointer_mode' => null, 'php_version' => $versions[$name], 'docroot' => $this->docrootOf($name, $taken, $notes), 'is_primary' => $name === $main];
        }

        return [...$domains, ...$children];
    }

    /**
     * The folder DirectAdmin served domain from: its public_html, or, when
     * the backup holds none (DirectAdmin can serve a domain from another
     * folder through its custom httpd configuration, which the backup does
     * not carry), the one folder of it with a home page. Folders other
     * websites are served from (taken) are not that one.
     *
     * @param  list<string>  $taken
     * @param  list<string>  $notes
     */
    private function docrootOf(string $domain, array $taken, array &$notes): string
    {
        $own = 'domains/'.$domain.'/public_html';
        $folders = collect($this->folders)->keyBy('name');
        $https = $folders->get('domains/'.$domain.'/private_html');

        if ($https !== null && $https['type'] === 'directory' && $https['bytes'] > 0) {
            $notes[] = self::note(':domain had a folder of its own for HTTPS, private_html: here HTTPS serves the same folder as HTTP, so private_html is kept but not served.', ['domain' => $domain]);
        }

        // A public_html that links to another folder: the panel here serves
        // a website from a folder, never through a link in its place.
        $public = $folders->get($own);

        if ($public !== null && $public['type'] === 'link') {
            $linked = $this->linkedFolder($domain, (string) $public['target']);

            if ($linked !== null) {
                $notes[] = self::note(':domain had its public_html link to :folder: it is served from that folder.', ['domain' => $domain, 'folder' => $linked]);

                return $linked;
            }

            $this->unservedLinks[] = $own;
            $notes[] = self::note(':domain had its public_html link to :target, which cannot be a website folder here: the link is left out, and the domain gets an empty public_html.', ['domain' => $domain, 'target' => (string) $public['target']]);

            return $own;
        }

        // Without the folders the agent saw, or with public_html or nothing
        // of the domain in the backup, the domain keeps its own folder.
        if ($folders->isEmpty() || $folders->has($own) || ! $folders->has('domains/'.$domain)) {
            return $own;
        }

        $candidates = array_values(array_filter($this->webFolders, function (string $folder) use ($domain, $taken): bool {
            $inside = explode('/', substr($folder, strlen('domains/'.$domain.'/')));

            return str_starts_with($folder, 'domains/'.$domain.'/')
                && ! in_array($inside[0], self::NOT_WEBSITES, true)
                && array_intersect($inside, ['vendor', 'node_modules']) === []
                && ! collect($taken)->contains(fn (string $root): bool => $folder === $root || str_starts_with($folder, $root.'/'));
        }));

        sort($candidates);
        $public = array_values(array_filter($candidates, fn (string $folder): bool => str_ends_with($folder, '/public')));
        $found = match (true) {
            count($candidates) === 1 => $candidates[0],
            count($public) === 1 => $public[0],
            default => null,
        };

        if ($found !== null) {
            $notes[] = self::note(':domain has no public_html in the backup, so DirectAdmin served it from another folder: it is served from :folder, its folder with a home page. Check that this is the right one.', ['domain' => $domain, 'folder' => $found]);

            return $found;
        }

        $notes[] = $candidates === []
            ? self::note(':domain has no public_html in the backup and no other folder of it holds a home page: its files are kept in domains/:domain, and it gets an empty public_html.', ['domain' => $domain])
            : self::note(':domain has no public_html in the backup, so DirectAdmin served it from another folder: choose its website folder in Domains, such as :folders.', ['domain' => $domain, 'folders' => implode(', ', array_slice($candidates, 0, 5))]);

        return $own;
    }

    /**
     * The folder, relative to the home, that the link target in the folder
     * of domain leads to, when a website may be served from it here.
     */
    private function linkedFolder(string $domain, string $target): ?string
    {
        $path = match (true) {
            $target === '' => null,
            str_starts_with($target, $this->homedir().'/') => substr($target, strlen($this->homedir()) + 1),
            str_starts_with($target, '/') => null,
            default => 'domains/'.$domain.'/'.$target,
        };

        if ($path === null) {
            return null;
        }

        $parts = [];

        foreach (explode('/', $path) as $part) {
            if ($part === '' || $part === '.') {
                continue;
            }

            if ($part !== '..') {
                $parts[] = $part;

                continue;
            }

            if ($parts === []) {
                return null;
            }

            array_pop($parts);
        }

        $folder = implode('/', $parts);

        return DocumentRoot::isValid($folder) && $folder !== 'domains/'.$domain.'/public_html' ? $folder : null;
    }

    /**
     * domains/ comes over as it is, but for DirectAdmin's own logs and
     * statistics, and each website is served from the folder DirectAdmin
     * served it from. A folder the panel here cannot serve a website from
     * (outside domains/, or with names it does not take) moves into the
     * website's own folder instead, as other panels' websites do.
     *
     * @param  list<array{name: string, type: string, docroot: string|null}>  $domains
     * @param  list<string>  $notes
     * @return array{0: list<array{from: string, to: string, mail: bool}>, 1: array<string, string>, 2: array<string, string>}
     */
    protected function websiteRules(array $domains, string $username, array &$notes): array
    {
        $rules = [['from' => 'domains', 'to' => 'domains', 'mail' => false]];
        $docroots = [];
        $roots = [];

        foreach ($this->unservedLinks as $link) {
            $rules[] = ['from' => $link, 'to' => '', 'mail' => false];
        }

        foreach ($this->folders as $folder) {
            $parts = explode('/', $folder['name']);

            if (count($parts) === 3 && $folder['type'] === 'directory' && in_array($parts[2], self::WEBSITE_OWN_FOLDERS, true)) {
                $rules[] = ['from' => $folder['name'], 'to' => '', 'mail' => false];
            }
        }

        foreach ($domains as $domain) {
            $root = $domain['docroot'];

            if ($root === null || $root === 'domains/'.$domain['name'].'/public_html') {
                continue;
            }

            if (DocumentRoot::isValid($root)) {
                $roots[$domain['name']] = $root;

                continue;
            }

            if (isset($docroots[$root])) {
                $notes[] = self::note(':domain shared its folder with another website; its files went to that one.', ['domain' => $domain['name']]);

                continue;
            }

            $docroots[$root] = '/home/'.$username.'/domains/'.$domain['name'].'/public_html';
            $rules[] = ['from' => $root, 'to' => 'domains/'.$domain['name'].'/public_html', 'mail' => false];
            $notes[] = self::note(':domain was served from :folder, which cannot be a website folder here: its files moved to domains/:domain/public_html.', ['domain' => $domain['name'], 'folder' => $root]);
        }

        return [$rules, $docroots, $roots];
    }

    /**
     * The subdomains of domain, each served from the folder DirectAdmin
     * gave it: the one its docroot override names, else its folder in the
     * domain's public_html. Without an override of its own a subdomain runs
     * the PHP of its domain (version).
     *
     * @param  list<string>  $phpVersions
     * @param  array<int|string, string>  $phpOptions
     * @param  list<string>  $notes
     * @return list<array{name: string, type: string, parent: string, pointer_mode: null, php_version: string|null, docroot: string|null, is_primary: bool}>
     */
    private function subdomainsOf(string $domain, ?string $version, array $phpVersions, array $phpOptions, array &$notes): array
    {
        $overrides = [];

        foreach (self::lines($this->files['backup/'.$domain.'/domain.subdomains.docroot.override'] ?? '') as $line) {
            [$label, $query] = array_pad(explode('=', $line, 2), 2, '');
            parse_str($query, $settings);
            $overrides[strtolower($label)] = $settings;
        }

        $subdomains = [];

        foreach (self::lines($this->files['backup/'.$domain.'/subdomain.list'] ?? '') as $label) {
            $label = strtolower($label);
            $name = $label.'.'.$domain;

            if (! $this->wellFormed($name, $notes)) {
                continue;
            }

            $override = $overrides[$label] ?? [];
            $root = is_string($override['public_html'] ?? null) ? trim($override['public_html'], '/') : 'domains/'.$domain.'/public_html/'.$label;
            $docroot = $root !== '' && preg_match('#(^|/)\.\.?(/|$)#', $root) !== 1 ? $root : null;

            if ($docroot === null) {
                $notes[] = self::note('The files of :domain are left out: its folder is not in the home.', ['domain' => $name]);
            }

            $choice = $override['php1_select'] ?? null;
            $php = is_string($choice) && $choice !== '' ? $this->phpVersionOf($name, $choice, $phpVersions, $phpOptions, $notes) : $version;
            $subdomains[] = ['name' => $name, 'type' => DomainType::Subdomain->value, 'parent' => $domain, 'pointer_mode' => null, 'php_version' => $php, 'docroot' => $docroot, 'is_primary' => false];
        }

        return $subdomains;
    }

    /**
     * The pointers of domain: aliases, and redirects (type=pointer).
     *
     * @param  list<string>  $notes
     * @return list<array{name: string, type: string, parent: string, pointer_mode: string, php_version: null, docroot: null, is_primary: bool}>
     */
    private function pointersOf(string $domain, array &$notes): array
    {
        $pointers = [];

        foreach (self::lines($this->files['backup/'.$domain.'/domain.pointers'] ?? '') as $line) {
            [$name, $query] = array_pad(explode('=', $line, 2), 2, '');
            $name = strtolower($name);
            parse_str($query, $settings);

            if ($this->wellFormed($name, $notes)) {
                $mode = ($settings['type'] ?? 'alias') === 'pointer' ? PointerMode::Redirect : PointerMode::Alias;
                $pointers[] = ['name' => $name, 'type' => DomainType::Pointer->value, 'parent' => $domain, 'pointer_mode' => $mode->value, 'php_version' => null, 'docroot' => null, 'is_primary' => false];
            }
        }

        return $pointers;
    }

    /**
     * The mailboxes in email/passwd of each domain, with their quotas from
     * email/quota (0 is no limit).
     *
     * @return list<array{domain: string, local_part: string, hash: string, quota_bytes: int|null}>
     */
    protected function mailboxEntries(): array
    {
        $entries = [];

        foreach ($this->files as $name => $content) {
            if (preg_match('#^backup/([^/]+)/email/passwd$#D', $name, $matches) !== 1) {
                continue;
            }

            $domain = strtolower($matches[1]);
            $quotas = [];

            foreach (self::lines($this->files['backup/'.$domain.'/email/quota'] ?? '') as $line) {
                [$local, $bytes] = array_pad(explode(':', $line, 2), 2, '');

                if (ctype_digit(trim($bytes))) {
                    $quotas[strtolower($local)] = (int) $bytes;
                }
            }

            foreach (self::lines($content) as $line) {
                [$local, $hash] = array_pad(explode(':', $line, 3), 2, '');
                $local = strtolower($local);

                if ($local !== '') {
                    $entries[] = ['domain' => $domain, 'local_part' => $local, 'hash' => $hash, 'quota_bytes' => $quotas[$local] ?? null];
                }
            }
        }

        return $entries;
    }

    /**
     * @return array{from: string, to: string}
     */
    protected function mailRule(string $domain, string $localPart): array
    {
        return ['from' => 'imap/'.$domain.'/'.$localPart, 'to' => 'imap/'.$domain.'/'.$localPart];
    }

    /**
     * The users in <database>.conf of each database: user=settings, with
     * the hash of the password in passwd.
     *
     * @return array<string, array{hash: string, databases: list<string>}>
     */
    protected function databaseLogins(): array
    {
        $logins = [];

        foreach ($this->dumps as $dump) {
            foreach (self::lines($this->files['backup/'.$dump['name'].'.conf'] ?? '') as $line) {
                [$user, $query] = array_pad(explode('=', $line, 2), 2, '');

                if (in_array($user, ['accesshosts', 'db_collation'], true) || $user === '') {
                    continue;
                }

                parse_str($query, $settings);
                $logins[$user] ??= ['hash' => '', 'databases' => []];

                if ($logins[$user]['hash'] === '' && is_string($settings['passwd'] ?? null)) {
                    $logins[$user]['hash'] = $settings['passwd'];
                }

                $logins[$user]['databases'][] = $dump['name'];
            }
        }

        return $logins;
    }

    /**
     * The forwarders in email/aliases of each domain (local: targets) and
     * its catch-all in email.conf. Automatic replies are noted.
     *
     * @param  list<string>  $notes
     * @return list<array{domain: string, local_part: string, targets: list<string>}>
     */
    protected function forwarderEntries(array &$notes): array
    {
        $entries = [];

        foreach ($this->files as $name => $content) {
            if (preg_match('#^backup/([^/]+)/email/aliases$#D', $name, $matches) !== 1) {
                continue;
            }

            $domain = strtolower($matches[1]);

            foreach (self::lines($content) as $line) {
                [$local, $targets] = array_pad(array_map('trim', explode(':', $line, 2)), 2, '');

                if ($local !== '' && ! str_starts_with($local, '#')) {
                    $entries[] = ['domain' => $domain, 'local_part' => strtolower($local), 'targets' => explode(',', $targets)];
                }
            }

            $catchAll = self::keyValues($this->files['backup/'.$domain.'/email/email.conf'] ?? '')['catchall'] ?? '';
            $entries[] = ['domain' => $domain, 'local_part' => '*', 'targets' => [$catchAll]];

            foreach (['autoresponder.conf', 'vacation.conf'] as $replies) {
                if (trim($this->files['backup/'.$domain.'/email/'.$replies] ?? '') !== '') {
                    $notes[] = self::note('The automatic replies of :domain are left out: set them again in the panel.', ['domain' => $domain]);

                    break;
                }
            }
        }

        return $entries;
    }

    /**
     * The jobs in crontab.conf: number=line.
     *
     * @return list<string>
     */
    protected function cronLines(): array
    {
        $lines = [];

        foreach (self::lines($this->files['backup/crontab.conf'] ?? '') as $line) {
            if (preg_match('/^\d+=(.+)$/D', $line, $matches) === 1) {
                $lines[] = $matches[1];
            }
        }

        return $lines;
    }

    /**
     * @return list<string>
     */
    protected function ownFiles(): array
    {
        return self::DIRECTADMIN_FILES;
    }

    protected function homedir(): string
    {
        return '/home/'.$this->user;
    }

    /**
     * What backup/user.conf says of the account.
     *
     * @return array<string, string>
     */
    private function userConf(): array
    {
        return self::keyValues($this->files['backup/user.conf'] ?? '');
    }

    /**
     * What domain.conf says of domain.
     *
     * @return array<string, string>
     */
    private function settingsOf(string $domain): array
    {
        return self::keyValues($this->files['backup/'.$domain.'/domain.conf'] ?? '');
    }

    /**
     * The PHP version of a website that ran PHP option choice of the
     * DirectAdmin server: the version the administrator named for that
     * option when it is installed here, else the default (null), noted when
     * the website did not run the server's first option.
     *
     * @param  list<string>  $phpVersions
     * @param  array<int|string, string>  $phpOptions
     * @param  list<string>  $notes
     */
    private function phpVersionOf(string $domain, string $choice, array $phpVersions, array $phpOptions, array &$notes): ?string
    {
        $version = $phpOptions[$choice] ?? null;

        if ($version !== null && in_array($version, $phpVersions, true)) {
            return $version;
        }

        if ($version !== null) {
            $notes[] = self::note(':domain used PHP :version (option :choice of DirectAdmin), which this server does not have: it gets the default version.', ['domain' => $domain, 'version' => $version, 'choice' => $choice]);
        } elseif ($choice !== '1') {
            $notes[] = self::note(':domain used PHP option :choice of DirectAdmin, whose version the backup does not name: it gets the default version. Name the versions of the DirectAdmin options when importing, or choose its version again.', ['domain' => $domain, 'choice' => $choice]);
        }

        return null;
    }
}
