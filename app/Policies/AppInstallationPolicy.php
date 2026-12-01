<?php

namespace App\Policies;

use App\Models\AppInstallation;
use App\Models\User;
use Illuminate\Auth\Access\Response;

class AppInstallationPolicy
{
    /**
     * Accounts may only delete their own apps. Other accounts' apps are
     * reported as missing so their existence is not revealed.
     */
    public function delete(User $user, AppInstallation $app): Response
    {
        return $app->user_id === $user->id
            ? Response::allow()
            : Response::denyAsNotFound();
    }
}
