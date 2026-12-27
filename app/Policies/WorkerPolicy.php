<?php

namespace App\Policies;

use App\Models\User;
use App\Models\Worker;
use Illuminate\Auth\Access\Response;

class WorkerPolicy
{
    /**
     * Accounts may only see the output of, change and delete their own
     * background processes. Those of other accounts are reported as missing
     * so their existence is not revealed.
     */
    public function update(User $user, Worker $worker): Response
    {
        return $worker->user_id === $user->id
            ? Response::allow()
            : Response::denyAsNotFound();
    }
}
