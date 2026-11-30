<?php

namespace Tests\Unit;

use PHPUnit\Framework\TestCase;
use RecursiveDirectoryIterator;
use RecursiveIteratorIterator;

/**
 * The server's messages (validation errors, toasts, alerts) are written in
 * English with __() and translated in lang/id.json, the file the React UI
 * uses too. A message without a translation shows in English to a panel
 * used in Indonesian.
 */
class ServerMessageTranslationsTest extends TestCase
{
    public function test_every_message_of_the_server_has_an_indonesian_translation()
    {
        $lines = json_decode((string) file_get_contents(dirname(__DIR__, 2).'/lang/id.json'), true, 512, JSON_THROW_ON_ERROR);
        $messages = self::messages();

        $missing = array_keys(array_filter(
            $messages,
            fn (string $where, string $message): bool => ! isset($lines[$message]) || $lines[$message] === '',
            ARRAY_FILTER_USE_BOTH,
        ));

        $this->assertGreaterThan(500, count($messages));
        $this->assertSame([], array_map(fn (string $message): string => "{$messages[$message]} {$message}", $missing), 'Translate these messages in lang/id.json.');
    }

    /**
     * Every message written as a literal in __(), trans() or trans_choice()
     * in app/ and routes/, with where it is first used. Keys of Laravel's
     * own files (auth.failed, validation.required) are not messages of
     * lang/id.json and are left out.
     *
     * @return array<string, string>
     */
    private static function messages(): array
    {
        $root = dirname(__DIR__, 2);
        $files = glob($root.'/routes/*.php') ?: [];

        foreach (new RecursiveIteratorIterator(new RecursiveDirectoryIterator($root.'/app')) as $file) {
            if ($file->isFile() && $file->getExtension() === 'php') {
                $files[] = $file->getPathname();
            }
        }

        $messages = [];

        foreach ($files as $path) {
            $tokens = token_get_all((string) file_get_contents($path));

            foreach ($tokens as $index => $token) {
                if (! is_array($token) || $token[0] !== T_STRING || ! in_array($token[1], ['__', 'trans', 'trans_choice'], true)) {
                    continue;
                }

                $literal = self::firstArgument($tokens, $index);

                if ($literal === null || preg_match('/^[\w-]+(\.[\w*-]+)+$/', $literal) === 1) {
                    continue;
                }

                $messages[$literal] ??= substr($path, strlen($root) + 1).':'.$token[2];
            }
        }

        return $messages;
    }

    /**
     * The string literal a call starts with, unless the argument goes on
     * (a concatenation) or is not a literal at all.
     *
     * @param  array<int, array{0: int, 1: string, 2: int}|string>  $tokens
     */
    private static function firstArgument(array $tokens, int $index): ?string
    {
        $next = fn (int $at): int => is_array($tokens[$at] ?? null) && $tokens[$at][0] === T_WHITESPACE ? $at + 1 : $at;

        $open = $next($index + 1);

        if (($tokens[$open] ?? null) !== '(') {
            return null;
        }

        $argument = $next($open + 1);
        $after = $next($argument + 1);
        $token = $tokens[$argument] ?? null;

        if (! is_array($token) || $token[0] !== T_CONSTANT_ENCAPSED_STRING || ! in_array($tokens[$after] ?? null, [',', ')'], true)) {
            return null;
        }

        return stripcslashes(substr($token[1], 1, -1));
    }
}
