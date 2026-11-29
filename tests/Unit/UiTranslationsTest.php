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
     * @var array{untranslated: list<array{file: string, line: int, rule: string, text: string}>, indonesian: list<array{file: string, line: int, text: string}>, module_level: list<array{file: string, line: int, text: string}>, keys: list<array{file: string, line: int, key: string}>}|null
     */
    private static ?array $report = null;

    public function test_every_text_of_the_ui_goes_through_the_translations()
    {
        $findings = [...self::report()['untranslated'], ...self::report()['indonesian']];

        $this->assertGreaterThan(1000, count(self::report()['keys']));
        $this->assertSame([], self::describe($findings), 'Write this text in English inside t(), tc() or tk(), and its translation in lang/id.json.');
    }

    public function test_the_checker_finds_each_kind_of_text_that_skips_the_translations()
    {
        $report = self::check('tests/i18n/fixtures');

        $this->assertSame(
            ['Every minute', 'Save changes', 'Search a domain', 'Server status', 'Something broke', 'Working'],
            self::sorted(array_column($report['untranslated'], 'text')),
        );
        $this->assertSame(['Akun ini tidak aktif'], array_column($report['indonesian'], 'text'));
        $this->assertSame(["'Too early'"], array_column($report['module_level'], 'text'));
        $this->assertSame(['Every hour', 'Idle', 'Saved', 'Too early'], self::sorted(array_column($report['keys'], 'key')));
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
     * The checker's report on the panel's code, read once for all the tests.
     *
     * @return array{untranslated: list<array{file: string, line: int, rule: string, text: string}>, indonesian: list<array{file: string, line: int, text: string}>, module_level: list<array{file: string, line: int, text: string}>, keys: list<array{file: string, line: int, key: string}>}
     */
    private static function report(): array
    {
        return self::$report ??= self::check('resources/js');
    }

    /**
     * @return array{untranslated: list<array{file: string, line: int, rule: string, text: string}>, indonesian: list<array{file: string, line: int, text: string}>, module_level: list<array{file: string, line: int, text: string}>, keys: list<array{file: string, line: int, key: string}>}
     */
    private static function check(string $folder): array
    {
        $process = new Process(['node', 'tests/i18n/check-ui-text.mjs', $folder], dirname(__DIR__, 2));
        $process->mustRun();

        return json_decode($process->getOutput(), true, 512, JSON_THROW_ON_ERROR);
    }

    /**
     * @param  list<string>  $texts
     * @return list<string>
     */
    private static function sorted(array $texts): array
    {
        sort($texts);

        return $texts;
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
