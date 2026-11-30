<?php

namespace App\Policies;

use App\Models\User;
use App\Models\WordpressSite;
use Illuminate\Auth\Access\Response;

class WordpressSitePolicy
{
    /**
     * Accounts may only look after their own WordPress sites. Other
     * accounts' sites are reported as missing so their existence is not
     * revealed.
     */
    public function update(User $user, WordpressSite $site): Response
    {
        return $site->user_id === $user->id
            ? Response::allow()
            : Response::denyAsNotFound();
    }

    /**
     * Accounts may only delete their own WordPress sites.
     */
    public function delete(User $user, WordpressSite $site): Response
    {
        return $this->update($user, $site);
    }
}
