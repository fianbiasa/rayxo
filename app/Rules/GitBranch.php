<?php

namespace App\Rules;

use Closure;
use Illuminate\Contracts\Validation\ValidationRule;

/**
 * A branch name git accepts (git check-ref-format --branch), as the agent
 * checks it (gitdeploy.ValidBranch): letters, digits, dots, dashes,
 * underscores and slashes, at most 100 characters.
 */
class GitBranch implements ValidationRule
{
    public const MAX_LENGTH = 100;

    public function validate(string $attribute, mixed $value, Closure $fail): void
    {
        if (! is_string($value) || ! self::isValid($value)) {
            $fail('The branch must be a branch name such as main or release/1.2.')->translate();
        }
    }

    public static function isValid(string $branch): bool
    {
        if ($branch === '' || strlen($branch) > self::MAX_LENGTH || $branch === 'HEAD'
            || preg_match('~^[A-Za-z0-9._/-]+$~D', $branch) !== 1) {
            return false;
        }

        foreach (['-', '/', '.'] as $start) {
            if (str_starts_with($branch, $start)) {
                return false;
            }
        }

        foreach (['/', '.', '.lock'] as $end) {
            if (str_ends_with($branch, $end)) {
                return false;
            }
        }

        foreach (['..', '//', '/.', '.lock/'] as $part) {
            if (str_contains($branch, $part)) {
                return false;
            }
        }

        return true;
    }
}
