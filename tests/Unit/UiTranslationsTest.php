<?php

namespace Tests\Unit;

use PHPUnit\Framework\TestCase;
use Symfony\Component\Process\Process;

/**
 * The panel's text is written in English in the code and translated in
 * lang/id.json, the file the server's messages use too (see
 * resources/js/lib/i18n.ts). tests/i18n/check-ui-text.mjs reads the React
 * code with the TypeScript parser and reports text that skips the
 * translations; these tests refuse it.
 */
class UiTranslationsTest extends TestCase
{
    /**
     * Files whose text is still being moved to the translations, area by
     * area. A file leaves the list once it is done, and the list ends empty.
     *
     * @var list<string>
     */
    private const PENDING = [
        'resources/js/components/add-website-panel.tsx',
        'resources/js/components/alert-error.tsx',
        'resources/js/components/app-dock.tsx',
        'resources/js/components/app-sidebar-header.tsx',
        'resources/js/components/app-sidebar.tsx',
        'resources/js/components/backup-restore-dialog.tsx',
        'resources/js/components/certificate-generator.tsx',
        'resources/js/components/command-search.tsx',
        'resources/js/components/daily-bars.tsx',
        'resources/js/components/database-tools.tsx',
        'resources/js/components/dns-records.tsx',
        'resources/js/components/dns-template-panel.tsx',
        'resources/js/components/email-forwarders.tsx',
        'resources/js/components/email-mode.tsx',
        'resources/js/components/generated-password-input.tsx',
        'resources/js/components/impersonation-bar.tsx',
        'resources/js/components/manage-passkeys.tsx',
        'resources/js/components/manage-two-factor.tsx',
        'resources/js/components/package-form.tsx',
        'resources/js/components/package-select.tsx',
        'resources/js/components/pagination.tsx',
        'resources/js/components/passkey-item.tsx',
        'resources/js/components/passkey-register.tsx',
        'resources/js/components/passkey-verify.tsx',
        'resources/js/components/password-input.tsx',
        'resources/js/components/php-settings-form.tsx',
        'resources/js/components/remote-backups.tsx',
        'resources/js/components/server-backups.tsx',
        'resources/js/components/status-badge.tsx',
        'resources/js/components/system-backups.tsx',
        'resources/js/components/ticket-attachments.tsx',
        'resources/js/components/two-factor-recovery-codes.tsx',
        'resources/js/components/two-factor-setup-modal.tsx',
        'resources/js/components/ui/breadcrumb.tsx',
        'resources/js/components/ui/dialog.tsx',
        'resources/js/components/ui/sheet.tsx',
        'resources/js/components/ui/sidebar.tsx',
        'resources/js/components/ui/spinner.tsx',
        'resources/js/hooks/use-navigation.ts',
        'resources/js/layouts/settings/layout.tsx',
        'resources/js/lib/file-manager.ts',
        'resources/js/lib/tickets.ts',
        'resources/js/pages/admin/accounts/create.tsx',
        'resources/js/pages/admin/accounts/index.tsx',
        'resources/js/pages/admin/antivirus/index.tsx',
        'resources/js/pages/admin/audit-logs/index.tsx',
        'resources/js/pages/admin/backups/index.tsx',
        'resources/js/pages/admin/brute-force/index.tsx',
        'resources/js/pages/admin/dns/index.tsx',
        'resources/js/pages/admin/dns/show.tsx',
        'resources/js/pages/admin/firewall/index.tsx',
        'resources/js/pages/admin/ip-addresses/index.tsx',
        'resources/js/pages/admin/login-history/index.tsx',
        'resources/js/pages/admin/mail-queue/index.tsx',
        'resources/js/pages/admin/packages/create.tsx',
        'resources/js/pages/admin/packages/edit.tsx',
        'resources/js/pages/admin/packages/index.tsx',
        'resources/js/pages/admin/processes/index.tsx',
        'resources/js/pages/admin/reseller-packages/create.tsx',
        'resources/js/pages/admin/reseller-packages/edit.tsx',
        'resources/js/pages/admin/reseller-packages/index.tsx',
        'resources/js/pages/admin/server-settings/index.tsx',
        'resources/js/pages/admin/services/index.tsx',
        'resources/js/pages/admin/statistics/index.tsx',
        'resources/js/pages/admin/system-files/index.tsx',
        'resources/js/pages/admin/tasks/index.tsx',
        'resources/js/pages/admin/transfers/imports.tsx',
        'resources/js/pages/admin/transfers/index.tsx',
        'resources/js/pages/announcements/index.tsx',
        'resources/js/pages/auth/confirm-password.tsx',
        'resources/js/pages/auth/forgot-password.tsx',
        'resources/js/pages/auth/login-link.tsx',
        'resources/js/pages/auth/login.tsx',
        'resources/js/pages/auth/reset-password.tsx',
        'resources/js/pages/auth/two-factor-challenge.tsx',
        'resources/js/pages/auth/verify-email.tsx',
        'resources/js/pages/backups/index.tsx',
        'resources/js/pages/cron-jobs/index.tsx',
        'resources/js/pages/dashboard.tsx',
        'resources/js/pages/databases/index.tsx',
        'resources/js/pages/dns/index.tsx',
        'resources/js/pages/domains/index.tsx',
        'resources/js/pages/domains/logs.tsx',
        'resources/js/pages/domains/web.tsx',
        'resources/js/pages/email/index.tsx',
        'resources/js/pages/email/rules.tsx',
        'resources/js/pages/files/edit.tsx',
        'resources/js/pages/files/index.tsx',
        'resources/js/pages/files/sizes.tsx',
        'resources/js/pages/files/trash.tsx',
        'resources/js/pages/ftp/index.tsx',
        'resources/js/pages/postgres/index.tsx',
        'resources/js/pages/redirects/index.tsx',
        'resources/js/pages/redis/index.tsx',
        'resources/js/pages/reseller/backups/index.tsx',
        'resources/js/pages/reseller/branding.tsx',
        'resources/js/pages/reseller/dns-template.tsx',
        'resources/js/pages/settings/login-keys.tsx',
        'resources/js/pages/settings/notifications.tsx',
        'resources/js/pages/settings/profile.tsx',
        'resources/js/pages/settings/security.tsx',
        'resources/js/pages/ssh/index.tsx',
        'resources/js/pages/tickets/index.tsx',
        'resources/js/pages/tickets/show.tsx',
    ];

    /**
     * @var array{untranslated: list<array{file: string, line: int, rule: string, text: string}>, indonesian: list<array{file: string, line: int, text: string}>, module_level: list<array{file: string, line: int, text: string}>, keys: list<array{file: string, line: int, key: string}>}|null
     */
    private static ?array $report = null;

    public function test_every_text_of_the_ui_goes_through_the_translations()
    {
        $findings = array_filter(
            [...self::report()['untranslated'], ...self::report()['indonesian']],
            fn (array $finding): bool => ! in_array($finding['file'], self::PENDING, true),
        );

        $this->assertSame([], self::describe($findings), 'Write this text in English inside t(), tc() or tk(), and its translation in lang/id.json.');
    }

    public function test_files_with_all_their_text_translated_leave_the_pending_list()
    {
        $withFindings = array_column([...self::report()['untranslated'], ...self::report()['indonesian']], 'file');

        $this->assertSame([], array_values(array_diff(self::PENDING, $withFindings)), 'These files are fully translated: remove them from PENDING.');
    }

    public function test_text_is_never_translated_before_the_translations_load()
    {
        $this->assertSame([], self::describe(self::report()['module_level']), 'Outside a function, mark the text with tk() and translate it with t() where it is shown.');
    }

    public function test_every_text_of_the_ui_has_an_indonesian_translation()
    {
        $lines = self::indonesian();

        $missing = array_filter(
            self::report()['keys'],
            fn (array $key): bool => ! isset($lines[$key['key']]) || $lines[$key['key']] === '',
        );

        $this->assertSame([], array_map(fn (array $key): string => "{$key['file']}:{$key['line']} {$key['key']}", array_values($missing)), 'Translate these texts in lang/id.json.');
    }

    public function test_indonesian_translations_keep_the_placeholders_of_their_text()
    {
        $changed = [];

        foreach (self::indonesian() as $english => $indonesian) {
            if (self::placeholders($english) !== self::placeholders($indonesian)) {
                $changed[] = "{$english} => {$indonesian}";
            }
        }

        $this->assertSame([], $changed);
    }

    /**
     * The checker's report, read once for all the tests.
     *
     * @return array{untranslated: list<array{file: string, line: int, rule: string, text: string}>, indonesian: list<array{file: string, line: int, text: string}>, module_level: list<array{file: string, line: int, text: string}>, keys: list<array{file: string, line: int, key: string}>}
     */
    private static function report(): array
    {
        if (self::$report === null) {
            $process = new Process(['node', 'tests/i18n/check-ui-text.mjs'], dirname(__DIR__, 2));
            $process->mustRun();

            self::$report = json_decode($process->getOutput(), true, 512, JSON_THROW_ON_ERROR);
        }

        return self::$report;
    }

    /**
     * @return array<string, string>
     */
    private static function indonesian(): array
    {
        return json_decode((string) file_get_contents(dirname(__DIR__, 2).'/lang/id.json'), true, 512, JSON_THROW_ON_ERROR);
    }

    /**
     * The :placeholders of a text, in order of their names; ":Name" and
     * ":NAME" are the same placeholder as ":name".
     *
     * @return list<string>
     */
    private static function placeholders(string $text): array
    {
        preg_match_all('/:([A-Za-z_]+)/', $text, $matches);

        $names = array_values(array_unique(array_map('strtolower', $matches[1])));
        sort($names);

        return $names;
    }

    /**
     * @param  array<array-key, array{file: string, line: int, text: string}>  $findings
     * @return list<string>
     */
    private static function describe(array $findings): array
    {
        return array_map(fn (array $finding): string => "{$finding['file']}:{$finding['line']} {$finding['text']}", array_values($findings));
    }
}
