<?php

namespace Tests\Feature\Wordpress;

use App\Enums\TaskStatus;
use App\Enums\WordpressAutoUpdate;
use App\Enums\WordpressSiteStatus;
use App\Events\AgentTaskFinished;
use App\Jobs\DeliverAlert;
use App\Models\AuditLog;
use App\Models\Domain;
use App\Models\NotificationChannel;
use App\Models\Task;
use App\Models\User;
use App\Models\WordpressSite;
use App\Support\NotificationEvents;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Queue;
use Tests\TestCase;

class WordpressAutoUpdateTest extends TestCase
{
    use RefreshDatabase;

    private User $account;

    private Domain $domain;

    protected function setUp(): void
    {
        parent::setUp();

        Queue::fake();

        $this->account = User::factory()->create(['username' => 'budi']);
        $this->domain = Domain::factory()->for($this->account, 'account')->create(['name' => 'example.com']);
    }

    /**
     * @param  array<string, mixed>  $attributes
     */
    private function site(WordpressAutoUpdate $mode, array $attributes = []): WordpressSite
    {
        return WordpressSite::factory()->for($this->domain)->create(['auto_update' => $mode, ...$attributes]);
    }

    public function test_an_account_chooses_what_its_site_updates_by_itself()
    {
        $site = $this->site(WordpressAutoUpdate::Off);

        $this->actingAs($this->account)
            ->put(route('wordpress.auto-update', $site), ['auto_update' => 'minor'])
            ->assertRedirect()
            ->assertSessionHasNoErrors();

        $this->assertSame(WordpressAutoUpdate::Minor, $site->fresh()->auto_update);
        $this->assertSame(['from' => 'off', 'to' => 'minor'], AuditLog::query()->where('action', 'wordpress.auto_update_changed')->sole()->changes['auto_update']);
        $this->assertDatabaseCount('tasks', 0);
    }

    public function test_automatic_updates_take_only_the_choices_offered()
    {
        $site = $this->site(WordpressAutoUpdate::Off);

        $this->actingAs($this->account)
            ->put(route('wordpress.auto-update', $site), ['auto_update' => 'weekly'])
            ->assertSessionHasErrors('auto_update');

        $this->assertSame(WordpressAutoUpdate::Off, $site->fresh()->auto_update);
    }

    public function test_another_accounts_site_is_reported_missing()
    {
        $foreign = WordpressSite::factory()->create();

        $this->actingAs($this->account)
            ->put(route('wordpress.auto-update', $foreign), ['auto_update' => 'all'])
            ->assertNotFound();

        $this->assertSame(WordpressAutoUpdate::Off, $foreign->fresh()->auto_update);
    }

    public function test_the_nightly_run_updates_what_each_site_asked_for()
    {
        $off = $this->site(WordpressAutoUpdate::Off, ['path' => 'off']);
        $minor = $this->site(WordpressAutoUpdate::Minor, ['path' => 'minor']);
        $all = $this->site(WordpressAutoUpdate::All, ['path' => 'all']);
        $failed = $this->site(WordpressAutoUpdate::All, ['path' => 'failed', 'status' => WordpressSiteStatus::Failed]);

        $busy = $this->site(WordpressAutoUpdate::All, ['path' => 'busy']);
        $running = Task::create(['user_id' => $this->account->id, 'action' => 'wordpress.info', 'payload' => [], 'status' => TaskStatus::Running]);
        $busy->forceFill(['task_id' => $running->id])->save();

        $suspended = User::factory()->suspended()->create(['username' => 'sari']);
        $elsewhere = WordpressSite::factory()->for(Domain::factory()->for($suspended, 'account'))->create(['auto_update' => WordpressAutoUpdate::All]);

        $this->artisan('rayxo:update-wordpress')->assertSuccessful();

        $updates = Task::query()->where('action', 'wordpress.update')->get()->keyBy(fn (Task $task): string => $task->payload['path']);
        $this->assertSame(['minor', 'all'], $updates->keys()->all());

        $this->assertTrue($updates['minor']->payload['core']);
        $this->assertTrue($updates['minor']->payload['core_minor']);
        $this->assertFalse($updates['minor']->payload['all_plugins']);
        $this->assertFalse($updates['minor']->payload['all_themes']);

        $this->assertTrue($updates['all']->payload['core']);
        $this->assertFalse($updates['all']->payload['core_minor']);
        $this->assertTrue($updates['all']->payload['all_plugins']);
        $this->assertTrue($updates['all']->payload['all_themes']);

        $this->assertNull($updates['all']->actor_id, 'nobody asked for it in person');
        $this->assertSame($updates['minor']->id, $minor->fresh()->task_id);

        foreach ([$off, $failed, $elsewhere] as $site) {
            $this->assertNull($site->fresh()->task_id);
        }

        $this->assertSame($running->id, $busy->fresh()->task_id);
    }

    /**
     * A wordpress.update task on the site that failed, asked for by actor.
     */
    private function failedUpdate(WordpressSite $site, ?User $actor): void
    {
        $task = Task::create([
            'user_id' => $this->account->id,
            'actor_id' => $actor?->id,
            'action' => 'wordpress.update',
            'payload' => ['username' => 'budi'],
            'status' => TaskStatus::Failed,
        ]);
        $task->forceFill(['error' => 'Download failed. cURL error 28'])->save();
        $site->forceFill(['task_id' => $task->id])->save();

        event(new AgentTaskFinished($task));
    }

    public function test_a_failed_nightly_update_is_told_to_the_account()
    {
        $channel = NotificationChannel::factory()->for($this->account, 'user')->create(['events' => [NotificationEvents::WORDPRESS]]);
        $site = $this->site(WordpressAutoUpdate::All);

        $this->failedUpdate($site, null);

        Queue::assertPushed(DeliverAlert::class, fn (DeliverAlert $job): bool => $job->channelId === $channel->id);
        $this->assertSame('Download failed. cURL error 28', $site->fresh()->error);
    }

    public function test_a_failed_update_asked_for_in_person_is_not_told_again()
    {
        NotificationChannel::factory()->for($this->account, 'user')->create(['events' => [NotificationEvents::WORDPRESS]]);
        $site = $this->site(WordpressAutoUpdate::All);

        $this->failedUpdate($site, $this->account);

        Queue::assertNotPushed(DeliverAlert::class);
    }
}
