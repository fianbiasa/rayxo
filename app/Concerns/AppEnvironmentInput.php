<?php

namespace App\Concerns;

/**
 * The environment variables a Node.js or Python app form sends.
 */
trait AppEnvironmentInput
{
    /**
     * The env input as a list of name/value pairs, with each value as typed.
     * An empty value arrives as null (ConvertEmptyStringsToNull), which the
     * rules would refuse as not a string, so it is an empty string again.
     *
     * @return list<mixed>
     */
    protected function envInput(): array
    {
        $env = $this->input('env');

        if (! is_array($env)) {
            return [];
        }

        return array_map(
            fn (mixed $pair): mixed => is_array($pair) && array_key_exists('value', $pair) && $pair['value'] === null
                ? array_replace($pair, ['value' => ''])
                : $pair,
            array_values($env),
        );
    }
}
