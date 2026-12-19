<?php

namespace App\Policies;

use App\Models\GitRepository;
use App\Models\User;
use Illuminate\Auth\Access\Response;

class GitRepositoryPolicy
{
    /**
     * Accounts may only change and deploy their own repositories. Other
     * accounts' repositories are reported as missing so their existence is
     * not revealed.
     */
    public function update(User $user, GitRepository $repository): Response
    {
        return $this->own($user, $repository);
    }

    /**
     * Accounts may only delete their own repositories.
     */
    public function delete(User $user, GitRepository $repository): Response
    {
        return $this->own($user, $repository);
    }

    private function own(User $user, GitRepository $repository): Response
    {
        return $repository->user_id === $user->id
            ? Response::allow()
            : Response::denyAsNotFound();
    }
}
