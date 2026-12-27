<?php

namespace App\Enums;

/**
 * What the panel last asked of the server for a background process. How the
 * process is doing is only known to the server (see WorkerStateService).
 */
enum WorkerStatus: string
{
    // The agent sets it up, restarts it or stops it.
    case Pending = 'pending';
    // The server has it as it is set here: running, or stopped when paused.
    case Active = 'active';
    case Failed = 'failed';
    // Brought back by a restore: it starts once its files are back.
    case Restoring = 'restoring';
}
