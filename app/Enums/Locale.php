<?php

namespace App\Enums;

/**
 * A language the panel can be shown in. Its value names the file in lang/
 * that translates the panel's English text; English itself needs none.
 */
enum Locale: string
{
    case Indonesian = 'id';
    case English = 'en';

    /**
     * The language's own name for itself, as a language menu shows it.
     */
    public function label(): string
    {
        return match ($this) {
            self::Indonesian => 'Bahasa Indonesia',
            self::English => 'English',
        };
    }
}
