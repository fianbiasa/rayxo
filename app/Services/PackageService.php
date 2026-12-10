<?php

namespace App\Services;

use App\Models\Package;
use App\Models\User;
use App\Support\ResellerLimits;
use Illuminate\Support\Facades\DB;
use Illuminate\Validation\ValidationException;

/**
 * Creates, changes and deletes hosting packages, of the administrators or
 * of a reseller, whose packages must fit its reseller package. Accounts on a package
 * follow its new limits right away; when its disk, inode or resource limits
 * change, their quotas on the server are queued for the agent.
 */
class PackageService
{
    public function __construct(
        private AuditLogger $audit,
        private QuotaService $quotas,
        private DomainService $domains,
        private SshService $ssh,
    ) {}

    /**
     * Create a package owned by the actor.
     *
     * @param  array<string, mixed>  $data  Validated name, description, limits and ssl.
     */
    public function create(array $data, User $actor): Package
    {
        if ($actor->isReseller()) {
            ResellerLimits::for($actor)->ensurePackageFits($data);
        }

        return DB::transaction(function () use ($data, $actor): Package {
            $package = new Package($data);

            $package->forceFill(['owner_id' => $actor->id])->save();

            $this->audit->record('package.created', $package, ['name' => $package->name], $actor);

            return $package;
        });
    }

    /**
     * Change a package. The audit log records the old and new value of
     * every field that changed. When the disk, inode or resource limits
     * changed, the quota of every account on the package is queued again.
     *
     * @param  array<string, mixed>  $data  Validated name, description, limits and ssl.
     */
    public function update(Package $package, array $data, User $actor): void
    {
        $owner = $package->owner;

        $package->fill($data);

        if (! $package->isDirty()) {
            return;
        }

        $changed = array_keys($package->getDirty());

        DB::transaction(function () use ($package, $owner, $data, $changed, $actor): void {
            // Lock the owner and check its limits inside the transaction, so two
            // edits of its packages at once cannot both measure the same
            // before-state and together exceed what the reseller may give out.
            if ($owner !== null && $owner->isReseller()) {
                User::query()->lockForUpdate()->find($owner->id);
                ResellerLimits::for($owner)->ensurePackageChangeFits($package, $data);
            }

            $from = array_intersect_key($package->getOriginal(), array_flip($changed));

            $package->save();

            $this->audit->record('package.updated', $package, [
                'name' => $package->name,
                'from' => $from,
                'to' => $package->only($changed),
            ], $actor);

            if (array_intersect($changed, ['disk_mb', 'inodes', ...Package::RESOURCE_LIMITS]) !== []) {
                $this->quotas->applyToPackage($package, $actor);
            }

            if (array_intersect(['cgi', 'proc_open'], $changed) !== []) {
                $this->domains->reapplyGatedWebsites(User::query()->where('package_id', $package->id), $actor);
            }

            if (in_array('ssh', $changed, true)) {
                $this->ssh->reapply(User::query()->where('package_id', $package->id), $actor);
            }
        });
    }

    /**
     * Delete a package that no account uses.
     *
     * @throws ValidationException When accounts still use the package.
     */
    public function delete(Package $package, User $actor): void
    {
        $accounts = $package->accounts()->count();

        if ($accounts > 0) {
            throw ValidationException::withMessages([
                'package' => __('This package is still used by :count account(s). Move them to another package first.', ['count' => $accounts]),
            ]);
        }

        DB::transaction(function () use ($package, $actor): void {
            $this->audit->record('package.deleted', $package, ['name' => $package->name], $actor);

            $package->delete();
        });
    }
}
