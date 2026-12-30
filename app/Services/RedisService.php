<?php

namespace App\Services;

use App\Enums\AccountStatus;
use App\Models\RedisInstance;
use App\Models\User;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Validator;
use Illuminate\Validation\ValidationException;

/**
 * Turns the per-account Redis cache on and off for hosting accounts. The
 * panel record is written right away and the change on the server is queued
 * for the agent (redis.provision / redis.deprovision), which runs one
 * redis-server per account as the account's own user.
 *
 * The password is generated here, stored encrypted so it can be shown to the
 * account, and sent to the agent inside the (encrypted) task payload to put
 * in the instance's config.
 */
class RedisService
{
    public function __construct(
        private TaskDispatcher $tasks,
        private AuditLogger $audit,
    ) {}

    /**
     * Turn on, or update, the account's Redis cache and have the agent
     * provision it. Calling it again is safe.
     *
     * @throws ValidationException
     */
    public function enable(User $account, User $actor, ?int $maxMemoryMB = null): RedisInstance
    {
        $this->ensureAccountIsActive($account);

        return DB::transaction(function () use ($account, $actor, $maxMemoryMB): RedisInstance {
            $instance = $account->redisInstance()->firstOrNew([]);

            if (! $instance->exists) {
                $instance->password = RedisInstance::newPassword();
            }

            if ($maxMemoryMB !== null) {
                $instance->max_memory_mb = $maxMemoryMB;
            }

            $instance->enabled = true;
            $instance->save();

            $this->dispatchProvision($instance, $account, $actor);
            $this->audit->record('redis.enabled', $account, ['max_memory_mb' => $instance->max_memory_mb], $actor);

            return $instance;
        });
    }

    /**
     * Turn off the account's Redis cache: the agent stops and removes the
     * instance; the panel record is kept, marked disabled.
     */
    public function disable(User $account, User $actor): void
    {
        $instance = $account->redisInstance;

        if ($instance === null) {
            return;
        }

        DB::transaction(function () use ($instance, $account, $actor): void {
            $instance->forceFill(['enabled' => false])->save();
            $this->tasks->dispatch('redis.deprovision', ['username' => $account->username], $account, $actor);
            $this->audit->record('redis.disabled', $account, [], $actor);
        });
    }

    /**
     * Give the cache a new password and re-provision it.
     *
     * @throws ValidationException
     */
    public function rotatePassword(User $account, User $actor): RedisInstance
    {
        $instance = $account->redisInstance;

        if ($instance === null || ! $instance->enabled) {
            throw ValidationException::withMessages(['redis' => __('Enable Redis before changing its password.')]);
        }

        return DB::transaction(function () use ($instance, $account, $actor): RedisInstance {
            $instance->forceFill(['password' => RedisInstance::newPassword()])->save();
            $this->dispatchProvision($instance, $account, $actor);
            $this->audit->record('redis.password_rotated', $account, [], $actor);

            return $instance;
        });
    }

    /**
     * The Redis cache of the account, for a backup; null when it is off. The
     * password is in it, like those of the PostgreSQL roles: the
     * configuration of the account's websites holds it too.
     *
     * @return array{password: string, max_memory_mb: int}|null
     */
    public function backupSettings(User $account): ?array
    {
        $instance = $account->redisInstance;

        return $instance === null || ! $instance->enabled ? null : [
            'password' => $instance->password,
            'max_memory_mb' => $instance->max_memory_mb,
        ];
    }

    /**
     * Turn on the Redis cache an account made again from a backup had, with
     * the same password, so its websites connect as before. Its content is
     * gone. Returns what was left out.
     *
     * @param  array<string, mixed>  $settings
     * @return list<string>
     */
    public function bringBack(User $account, array $settings, User $actor): array
    {
        $saved = $settings['redis'] ?? null;

        if (! is_array($saved) || $account->redisInstance()->exists()) {
            return [];
        }

        $validator = Validator::make($saved, [
            'password' => ['required', 'string', 'regex:/^[A-Za-z0-9]{16,128}$/D'],
            'max_memory_mb' => ['required', 'integer', 'min:16', 'max:8192'],
        ]);

        if ($validator->fails()) {
            return ['Redis: '.$validator->errors()->first()];
        }

        DB::transaction(function () use ($account, $saved, $actor): void {
            $instance = $account->redisInstance()->make(['max_memory_mb' => (int) $saved['max_memory_mb']]);
            $instance->password = $saved['password'];
            $instance->enabled = true;
            $instance->save();

            $this->dispatchProvision($instance, $account, $actor);
            $this->audit->record('redis.enabled', $account, ['max_memory_mb' => $instance->max_memory_mb], $actor);
        });

        return [];
    }

    /**
     * Remove the account's Redis instance when the account itself is being
     * deleted. Runs before account.delete so the instance is stopped before
     * the Linux user goes.
     */
    public function cleanup(User $account, User $actor): void
    {
        if ($account->redisInstance()->exists()) {
            $this->tasks->dispatch('redis.deprovision', ['username' => $account->username], $account, $actor);
        }
    }

    private function dispatchProvision(RedisInstance $instance, User $account, ?User $actor, string $action = 'redis.provision'): void
    {
        $this->tasks->dispatch($action, [
            'username' => $account->username,
            'password' => $instance->password,
            'max_memory_mb' => $instance->max_memory_mb,
        ], $account, $actor);
    }

    /**
     * Queue every Redis cache that is on again, on a new server the panel
     * was restored on. Those of suspended accounts stop with the account.
     */
    public function reapplyAll(?User $actor = null): int
    {
        $queued = 0;

        RedisInstance::query()
            ->where('enabled', true)
            ->with('account')
            ->orderBy('id')
            ->each(function (RedisInstance $instance) use ($actor, &$queued): void {
                if (in_array($instance->account->status, [AccountStatus::Active, AccountStatus::Suspended], true)) {
                    $this->dispatchProvision($instance, $instance->account, $actor);
                    $queued++;
                }
            });

        return $queued;
    }

    /**
     * Queue a drift check of every enabled Redis instance's config, for the
     * config-drift scan.
     */
    public function checkAll(?User $actor = null): int
    {
        $queued = 0;

        RedisInstance::query()
            ->where('enabled', true)
            ->with('account')
            ->orderBy('id')
            ->each(function (RedisInstance $instance) use ($actor, &$queued): void {
                $account = $instance->account;

                if (in_array($account->status, [AccountStatus::Active, AccountStatus::Suspended], true)) {
                    $this->dispatchProvision($instance, $account, $actor, 'redis.check');
                    $queued++;
                }
            });

        return $queued;
    }

    /**
     * @throws ValidationException
     */
    private function ensureAccountIsActive(User $account): void
    {
        if ($account->status !== AccountStatus::Active) {
            throw ValidationException::withMessages(['redis' => __('The account must be active to use Redis.')]);
        }
    }
}
