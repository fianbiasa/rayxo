<?php

namespace Tests\Feature\Backups;

use App\Agent\AgentClient;
use App\Agent\AgentException;
use App\Agent\FakeAgentClient;
use App\Enums\TaskStatus;
use App\Events\AgentTaskFinished;
use App\Jobs\ScanRestoredAccount;
use App\Models\Setting;
use App\Models\Task;
use App\Models\User;
use App\Services\ServerBackupService;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Queue;
use Mockery\MockInterface;
use PHPUnit\Framework\Attributes\DataProvider;
use Tests\TestCase;

/**
 * An account that was just imported or restored is looked at for viruses and
 * malware at once instead of the next night.
 */
class ScanRestoredFilesTest extends TestCase
{
    use RefreshDatabase;

    /**
     * @return array<string, array{action: string, status: TaskStatus, payload: array<string, mixed>, scanned: bool}>
     */
    public static function tasks(): array
    {
        return [
            'an import or a transfer' => ['action' => 'backup.server_restore', 'status' => TaskStatus::Success, 'payload' => ['files' => true, 'email' => false], 'scanned' => true],
            'a restore of the email' => ['action' => 'backup.restore', 'status' => TaskStatus::Success, 'payload' => ['files' => false, 'email' => true], 'scanned' => true],
            'a restore that failed halfway' => ['action' => 'backup.restore', 'status' => TaskStatus::Failed, 'payload' => ['files' => true, 'email' => true], 'scanned' => true],
            'a restore of databases only' => ['action' => 'backup.restore', 'status' => TaskStatus::Success, 'payload' => ['files' => false, 'email' => false, 'databases' => ['budi_blog']], 'scanned' => false],
            'a restore that goes on' => ['action' => 'backup.restore', 'status' => TaskStatus::Running, 'payload' => ['files' => true, 'email' => true], 'scanned' => false],
            'a backup' => ['action' => 'backup.create', 'status' => TaskStatus::Success, 'payload' => ['files' => true, 'email' => true], 'scanned' => false],
        ];
    }

    /**
     * @param  array<string, mixed>  $payload
     */
    #[DataProvider('tasks')]
    public function test_restored_files_are_scanned(string $action, TaskStatus $status, array $payload, bool $scanned): void
    {
        Queue::fake([ScanRestoredAccount::class]);

        $account = User::factory()->create(['username' => 'budi']);

        event(new AgentTaskFinished(Task::create(['user_id' => $account->id, 'action' => $action, 'payload' => ['username' => 'budi', ...$payload], 'status' => $status])));

        if (! $scanned) {
            Queue::assertNotPushed(ScanRestoredAccount::class);

            return;
        }

        // Not on the queue of the panel's own tasks, which a scan would hold up.
        Queue::assertPushedOn(ServerBackupService::QUEUE, ScanRestoredAccount::class, fn (ScanRestoredAccount $job): bool => $job->account->is($account));
    }

    public function test_the_malware_check_and_clamav_look_at_the_account(): void
    {
        $agent = $this->app->instance(AgentClient::class, new FakeAgentClient);
        Setting::create(['key' => 'clamav', 'value' => ['enabled' => true, 'scheduled' => true]]);

        ScanRestoredAccount::dispatchSync(User::factory()->create(['username' => 'budi']));

        $this->assertSame([
            ['method' => 'malware.scan', 'params' => ['changed' => true]],
            ['method' => 'clamav.scan', 'params' => ['path' => '/home/budi', 'restored' => true]],
        ], $agent->calls());
    }

    public function test_clamav_moves_nothing_when_its_nightly_scan_is_off(): void
    {
        $agent = $this->app->instance(AgentClient::class, new FakeAgentClient);
        Setting::create(['key' => 'clamav', 'value' => ['enabled' => true, 'scheduled' => false]]);

        ScanRestoredAccount::dispatchSync(User::factory()->create());

        $this->assertSame(['malware.scan'], array_column($agent->calls(), 'method'));
    }

    public function test_a_malware_check_that_cannot_start_does_not_keep_clamav_from_scanning(): void
    {
        Setting::create(['key' => 'clamav', 'value' => ['enabled' => true, 'scheduled' => true]]);

        $this->mock(AgentClient::class, function (MockInterface $mock) {
            $mock->shouldReceive('call')->once()->with('malware.scan', ['changed' => true], 60)->andThrow(new AgentException('the agent is busy'));
            $mock->shouldReceive('call')->once()->with('clamav.scan', ['path' => '/home/budi', 'restored' => true], 1800)->andThrow(new AgentException('the scan took too long'));
        });

        ScanRestoredAccount::dispatchSync(User::factory()->create(['username' => 'budi']));
    }
}
