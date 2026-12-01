<?php

namespace App\Enums;

/**
 * The apps RAYXO installs into a domain's folder, and how: each is made by
 * the agent (see its apps package) as the account.
 */
enum AppRecipe: string
{
    /** laravel/laravel, made with composer create-project. */
    case Laravel = 'laravel';

    /**
     * The app's name as people know it.
     */
    public function label(): string
    {
        return match ($this) {
            self::Laravel => 'Laravel',
        };
    }

    /**
     * The oldest PHP version the newest release of the app runs on; the
     * agent refuses an older one too.
     */
    public function minimumPhp(): string
    {
        return match ($this) {
            self::Laravel => '8.3',
        };
    }

    /**
     * The folder of the app that the website is served from.
     */
    public function publicFolder(): string
    {
        return match ($this) {
            self::Laravel => 'public',
        };
    }
}
