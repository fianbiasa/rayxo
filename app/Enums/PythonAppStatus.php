<?php

namespace App\Enums;

enum PythonAppStatus: string
{
    // The agent sets up the app's virtualenv: it makes one and installs the
    // app's packages in it.
    case Preparing = 'preparing';
    // The agent starts (or restarts) the app.
    case Pending = 'pending';
    case Active = 'active';
    case Failed = 'failed';
    // Brought back by a restore and still off: it is set up once the
    // restore has put its files back.
    case Restoring = 'restoring';

    /**
     * Whether the agent is still working on the app, so no other change of
     * it may start.
     */
    public function busy(): bool
    {
        return in_array($this, [self::Preparing, self::Pending, self::Restoring], true);
    }
}
