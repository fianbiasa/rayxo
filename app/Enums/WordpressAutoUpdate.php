<?php

namespace App\Enums;

/**
 * What the scheduler updates on a WordPress site at night.
 */
enum WordpressAutoUpdate: string
{
    case Off = 'off';

    /** Minor (security and maintenance) releases of the core only. */
    case Minor = 'minor';

    /** The core to its newest release, and every plugin and theme. */
    case All = 'all';
}
