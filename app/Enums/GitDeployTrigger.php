<?php

namespace App\Enums;

enum GitDeployTrigger: string
{
    // Deploy now, or the first deploy of a repository just added.
    case Manual = 'manual';
    // A push the Git server sent to the repository's webhook.
    case Webhook = 'webhook';
}
