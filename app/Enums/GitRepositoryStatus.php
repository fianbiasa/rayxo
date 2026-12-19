<?php

namespace App\Enums;

enum GitRepositoryStatus: string
{
    // Added and not deployed yet: an SSH repository waits for its deploy key
    // to be added to the Git server.
    case New = 'new';
    // A deploy is queued or running.
    case Deploying = 'deploying';
    // The last deploy succeeded.
    case Active = 'active';
    // The last deploy failed; the folder keeps what it had.
    case Failed = 'failed';
}
