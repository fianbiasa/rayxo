<?php

namespace App\Rules;

use Closure;
use Illuminate\Contracts\Validation\ValidationRule;

/**
 * Where a Git repository is, as the agent checks it (gitdeploy.ValidURL): an
 * HTTPS address without a user name or password in it (a private repository
 * uses its SSH address and a deploy key), an ssh:// address, or one like
 * git@github.com:owner/repo.git. Local paths, file://, git://, plain http://
 * and anything git could read as an option are refused.
 */
class GitRepositoryUrl implements ValidationRule
{
    public const MAX_LENGTH = 500;

    private const INVALID = 'Use an HTTPS or SSH address, such as https://github.com/owner/repo.git or git@github.com:owner/repo.git.';

    private const CREDENTIALS = 'The address must not hold a user name or password. For a private repository, use its SSH address with a deploy key.';

    public function validate(string $attribute, mixed $value, Closure $fail): void
    {
        $problem = is_string($value) ? self::problem($value) : self::INVALID;

        if ($problem !== null) {
            $fail($problem)->translate();
        }
    }

    /**
     * What is wrong with url, or null when it may be deployed from.
     */
    public static function problem(string $url): ?string
    {
        if ($url === '' || strlen($url) > self::MAX_LENGTH || str_starts_with($url, '-')
            || preg_match('~^[A-Za-z0-9._\~:/?#\[\]@!$&\'()*+,;=%-]+$~D', $url) !== 1) {
            return self::INVALID;
        }

        return str_contains($url, '://') ? self::schemeProblem($url) : self::scpProblem($url);
    }

    private static function schemeProblem(string $url): ?string
    {
        [$scheme, $rest] = explode('://', $url, 2);
        $scheme = strtolower($scheme);

        if (! in_array($scheme, ['https', 'ssh'], true) || str_contains($url, '?') || str_contains($url, '#')) {
            return self::INVALID;
        }

        $parts = parse_url($url);

        if ($parts === false) {
            return self::INVALID;
        }

        if (isset($parts['user']) || isset($parts['pass'])) {
            if ($scheme === 'https') {
                return self::CREDENTIALS;
            }

            if (isset($parts['pass']) || preg_match('/^[A-Za-z0-9._-]{1,64}$/D', (string) ($parts['user'] ?? '')) !== 1) {
                return self::INVALID;
            }
        }

        // The authority ends at the first slash; a colon at its end is a port
        // that was left out.
        $authority = explode('/', $rest, 2)[0];

        if (! self::validHost($parts['host'] ?? '') || str_ends_with($authority, ':')
            // parse_url refuses a port above 65535, not port 0.
            || (isset($parts['port']) && $parts['port'] < 1)) {
            return self::INVALID;
        }

        return trim($parts['path'] ?? '', '/') === '' ? self::INVALID : null;
    }

    private static function scpProblem(string $url): ?string
    {
        if (preg_match('~^([A-Za-z0-9._-]{1,64})@([^:/@]+):(.+)$~D', $url, $matches) !== 1) {
            return self::INVALID;
        }

        $path = $matches[3];

        if (! self::validHost($matches[2]) || str_starts_with($path, '-')
            || preg_match('~^[A-Za-z0-9._\~/-]+$~D', $path) !== 1 || trim($path, '/') === '') {
            return self::INVALID;
        }

        return null;
    }

    private static function validHost(string $host): bool
    {
        if ($host === '' || strlen($host) > 253) {
            return false;
        }

        if (filter_var($host, FILTER_VALIDATE_IP, FILTER_FLAG_IPV4) !== false) {
            return true;
        }

        return preg_match('/^[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?(\.[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?)*$/D', $host) === 1;
    }
}
