<?php

namespace App\Enums;

enum GitDeploymentStatus: string
{
    // Queued for the agent or running.
    case Running = 'running';
    case Success = 'success';
    case Failed = 'failed';
}
