<?php

namespace Tests\Feature\Notifications;

use App\Agent\AgentClient;
use App\Enums\SslStatus;
use App\Enums\TaskStatus;
use App\Events\AgentTaskFinished;
use App\Jobs\DeliverAlert;
use App\Jobs\SendVerificationCode;
use App\Models\Domain;
use App\Models\NotificationChannel;
use App\Models\Package;
use App\Models\Setting;
use App\Models\Task;
use App\Models\User;
use App\Services\DomainLimitService;
use App\Services\NotificationService;
use App\Services\TelegramBot;
use App\Support\NotificationEvents;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Http\Client\ConnectionException;
use Illuminate\Http\Client\Request as HttpRequest;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Facades\Queue;
use Inertia\Testing\AssertableInertia as Assert;
use Mockery\MockInterface;
use Tests\TestCase;

class NotificationTest extends TestCase
{
    use RefreshDatabase;

    private const TOKEN = '123456789:AAEhBOweik6ad6PsVMRxjeQKzjnB1x7hHj0';

    private User $admin;

    private User $reseller;

    private User $account;

    protected function setUp(): void
    {
        parent::setUp();

        Queue::fake();
        config(['app.url' => 'https://server.example.net:2222']);

        $this->admin = User::factory()->admin()->create();
        $this->reseller = User::factory()->reseller()->create();
        $this->account = User::factory()->create(['username' => 'budi', 'owner_id' => $this->reseller->id]);
    }

    public function test_an_account_chooses_alerts_its_role_may_get()
    {
        $this->actingAs($this->account)
            ->get(route('notifications.index'))
            ->assertInertia(fn (Assert $page) => $page
                ->component('settings/notifications')
                ->where('events', ['quota_exceeded', 'ssl_failed', 'ticket', 'wordpress', 'dnssec'])
                ->where('channels.email', null)
                ->where('telegram_bot', null));

        $this->actingAs($this->account)
            ->put(route('notifications.update', 'email'), ['target' => 'budi@example.com', 'events' => ['service_failed'], 'enabled' => true])
            ->assertSessionHasErrors('events.0');

        $this->actingAs($this->account)
            ->put(route('notifications.update', 'email'), ['target' => 'budi@example.com', 'events' => ['ssl_failed'], 'enabled' => true])
            ->assertSessionHasNoErrors();

        $channel = NotificationChannel::query()->sole();
        $this->assertSame(['email', 'budi@example.com', ['ssl_failed']], [$channel->type, $channel->target, $channel->events]);

        // Telegram needs the server's bot first, and a chat id.
        $this->actingAs($this->account)
            ->put(route('notifications.update', 'telegram'), ['target' => '123456789', 'events' => [], 'enabled' => true])
            ->assertSessionHasErrors('target');

        $this->actingAs($this->account)
            ->put(route('notifications.update', 'telegram'), ['target' => '@budi', 'events' => [], 'enabled' => true])
            ->assertSessionHasErrors(['target' => 'A Telegram chat id is a number, like 123456789.']);
    }

    public function test_the_administrator_sets_up_the_bot_and_its_token_stays_secret()
    {
        Http::fake(['api.telegram.org/*' => Http::response(['ok' => true, 'result' => ['username' => 'rayxo_alert_bot']])]);

        $this->actingAs($this->admin)
            ->put(route('admin.server-settings.telegram'), ['token' => self::TOKEN])
            ->assertSessionHasNoErrors();

        $this->assertSame('rayxo_alert_bot', app(TelegramBot::class)->username());
        $this->assertStringNotContainsString(self::TOKEN, json_encode(Setting::query()->where('key', TelegramBot::SETTING)->value('value')));
        Http::assertSent(fn (HttpRequest $request) => str_ends_with($request->url(), '/getMe'));

        $this->actingAs($this->admin)
            ->put(route('admin.server-settings.telegram'), ['token' => 'not-a-token'])
            ->assertSessionHasErrors('token');

        $this->actingAs($this->account)
            ->put(route('admin.server-settings.telegram'), ['token' => self::TOKEN])
            ->assertForbidden();

        $this->actingAs($this->admin)->delete(route('admin.server-settings.telegram.destroy'))->assertSessionHasNoErrors();
        $this->assertNull(app(TelegramBot::class)->username());
    }

    public function test_telegram_errors_never_carry_the_token()
    {
        Http::fake(['api.telegram.org/*' => Http::response(['ok' => false, 'description' => 'Unauthorized'], 401)]);

        $this->actingAs($this->admin)
            ->put(route('admin.server-settings.telegram'), ['token' => self::TOKEN])
            ->assertSessionHasErrors(['token' => 'Telegram did not accept the token: Unauthorized']);

        Http::fake(fn () => throw new ConnectionException('cURL error 28 for https://api.telegram.org/bot'.self::TOKEN.'/getMe'));

        $response = $this->actingAs($this->admin)->put(route('admin.server-settings.telegram'), ['token' => self::TOKEN]);

        $response->assertSessionHasErrors(['token' => 'Telegram did not accept the token: Telegram could not be reached.']);
        $this->assertStringNotContainsString(self::TOKEN, json_encode(session('errors')->all()));
    }

    public function test_setting_a_target_leaves_it_unverified_and_sends_it_a_code()
    {
        $this->actingAs($this->account)
            ->put(route('notifications.update', 'email'), ['target' => 'budi@example.com', 'events' => ['ssl_failed'], 'enabled' => true])
            ->assertSessionHasNoErrors();

        $channel = NotificationChannel::query()->sole();

        $this->assertNull($channel->verified_at);
        Queue::assertPushed(SendVerificationCode::class, fn (SendVerificationCode $job): bool => $job->channelId === $channel->id);
    }

    public function test_changing_the_target_unverifies_it_while_other_changes_keep_it_verified()
    {
        $channel = NotificationChannel::factory()->for($this->account)->create(['target' => 'old@example.com', 'events' => ['ssl_failed']]);

        // Only the events change: the target stays verified and gets no new code.
        $this->actingAs($this->account)
            ->put(route('notifications.update', 'email'), ['target' => 'old@example.com', 'events' => ['ticket'], 'enabled' => true])
            ->assertSessionHasNoErrors();

        $this->assertNotNull($channel->fresh()->verified_at);
        Queue::assertNotPushed(SendVerificationCode::class);

        // The target changes: it must prove itself again.
        $this->actingAs($this->account)
            ->put(route('notifications.update', 'email'), ['target' => 'new@example.com', 'events' => ['ticket'], 'enabled' => true])
            ->assertSessionHasNoErrors();

        $this->assertNull($channel->fresh()->verified_at);
        Queue::assertPushed(SendVerificationCode::class, fn (SendVerificationCode $job): bool => $job->channelId === $channel->id);
    }

    public function test_the_code_sent_to_the_target_verifies_it_and_cannot_be_used_twice()
    {
        $this->actingAs($this->account)
            ->put(route('notifications.update', 'email'), ['target' => 'budi@example.com', 'events' => ['ssl_failed'], 'enabled' => true]);

        $channel = NotificationChannel::query()->sole();
        $code = $this->sentCode($channel);

        // A wrong code is refused with a clear message and leaves it unverified.
        $this->actingAs($this->account)
            ->post(route('notifications.verify', 'email'), ['code' => $this->otherCode($code)])
            ->assertSessionHasErrors(['code' => 'This code is wrong or has expired. Ask for a new one.']);
        $this->assertNull($channel->fresh()->verified_at);

        // The real code verifies the target.
        $this->actingAs($this->account)
            ->post(route('notifications.verify', 'email'), ['code' => $code])
            ->assertSessionHasNoErrors();
        $this->assertNotNull($channel->fresh()->verified_at);

        // The code is single use: it no longer works.
        $this->actingAs($this->account)
            ->post(route('notifications.verify', 'email'), ['code' => $code])
            ->assertSessionHasErrors('code');
    }

    public function test_an_expired_code_is_refused()
    {
        $this->freezeTime();

        $this->actingAs($this->account)
            ->put(route('notifications.update', 'email'), ['target' => 'budi@example.com', 'events' => ['ssl_failed'], 'enabled' => true]);

        $channel = NotificationChannel::query()->sole();
        $code = $this->sentCode($channel);

        $this->travel(NotificationService::CHALLENGE_MINUTES + 1)->minutes();

        $this->actingAs($this->account)
            ->post(route('notifications.verify', 'email'), ['code' => $code])
            ->assertSessionHasErrors('code');
        $this->assertNull($channel->fresh()->verified_at);
    }

    public function test_an_alert_skips_an_unverified_target_and_reaches_a_verified_one()
    {
        $verified = NotificationChannel::factory()->for($this->account)->create(['events' => ['ssl_failed']]);
        $unverified = NotificationChannel::factory()->for($this->reseller)->unverified()->create(['events' => ['ssl_failed']]);

        $count = app(NotificationService::class)->aboutAccount($this->account, NotificationEvents::SSL_FAILED, fn (): array => ['SSL', 'Body'], 'verify:alert');

        $this->assertSame(1, $count);
        Queue::assertPushed(DeliverAlert::class, fn (DeliverAlert $job): bool => $job->channelId === $verified->id);
        Queue::assertNotPushed(DeliverAlert::class, fn (DeliverAlert $job): bool => $job->channelId === $unverified->id);
    }

    public function test_an_unverified_target_can_ask_for_a_fresh_code()
    {
        $channel = NotificationChannel::factory()->for($this->account)->unverified()->create();

        $this->actingAs($this->account)
            ->post(route('notifications.resend', 'email'))
            ->assertSessionHasNoErrors();

        $code = $this->sentCode($channel);
        $this->actingAs($this->account)
            ->post(route('notifications.verify', 'email'), ['code' => $code])
            ->assertSessionHasNoErrors();

        $this->assertNotNull($channel->fresh()->verified_at);
    }

    public function test_an_alert_about_an_account_reaches_it_its_reseller_and_the_administrators_once()
    {
        $everything = array_keys(NotificationEvents::ALL);

        foreach ([$this->account, $this->reseller, $this->admin] as $user) {
            NotificationChannel::factory()->for($user)->create(['events' => $everything]);
        }

        // Someone else's, one that is off and one for other alerts get nothing.
        NotificationChannel::factory()->create(['events' => $everything]);
        NotificationChannel::factory()->for($this->admin)->telegram()->create(['events' => ['ssl_failed'], 'enabled' => false]);
        NotificationChannel::factory()->for(User::factory()->admin())->create(['events' => ['service_failed']]);

        $notifications = app(NotificationService::class);

        $this->assertSame(3, $notifications->aboutAccount($this->account, NotificationEvents::QUOTA_EXCEEDED, fn (): array => ['Full', 'Body'], 'test:1'));
        $this->assertSame(0, $notifications->aboutAccount($this->account, NotificationEvents::QUOTA_EXCEEDED, fn (): array => ['Full', 'Body'], 'test:1'));

        Queue::assertPushed(DeliverAlert::class, 3);
    }

    public function test_each_recipient_gets_an_alert_in_its_own_language()
    {
        $this->account->forceFill(['locale' => 'id'])->save();
        $this->admin->forceFill(['locale' => 'en'])->save();
        $accountChannel = NotificationChannel::factory()->for($this->account)->create(['events' => ['ssl_failed']]);
        $adminChannel = NotificationChannel::factory()->for($this->admin)->create(['events' => ['ssl_failed']]);

        app(NotificationService::class)->aboutAccount(
            $this->account,
            NotificationEvents::SSL_FAILED,
            fn (): array => [__('No certificate for :domain', ['domain' => 'example.com']), __('Test alert')],
            'test:language',
        );

        Queue::assertPushed(DeliverAlert::class, fn (DeliverAlert $job): bool => $job->channelId === $accountChannel->id
            && $job->subject === 'Sertifikat untuk example.com gagal dibuat'
            && $job->body === 'Tes notifikasi');
        Queue::assertPushed(DeliverAlert::class, fn (DeliverAlert $job): bool => $job->channelId === $adminChannel->id
            && $job->subject === 'No certificate for example.com'
            && $job->body === 'Test alert');
        $this->assertSame('en', app()->getLocale());
    }

    public function test_a_verification_code_is_in_the_language_of_the_channels_owner()
    {
        config(['mail.default' => 'array']);
        $this->account->forceFill(['locale' => 'id'])->save();
        $channel = NotificationChannel::factory()->for($this->account)->unverified()->create(['target' => 'budi@example.com']);

        (new SendVerificationCode($channel->id, '482913'))->handle(app(TelegramBot::class));

        $sent = app('mailer')->getSymfonyTransport()->messages();
        $this->assertCount(1, $sent);
        $this->assertSame('Verifikasi notifikasi RAYXO kamu', $sent[0]->getOriginalMessage()->getSubject());
        $this->assertStringContainsString('Kode verifikasi kamu adalah 482913.', $sent[0]->getOriginalMessage()->getTextBody());
    }

    public function test_alerts_are_sent_by_email_and_telegram_and_failures_are_kept()
    {
        config(['mail.default' => 'array']);
        Setting::query()->create(['key' => TelegramBot::SETTING, 'value' => ['token' => encrypt(self::TOKEN, false), 'username' => 'rayxo_alert_bot']]);
        Http::fake(['api.telegram.org/*' => Http::sequence()
            ->push(['ok' => true, 'result' => []])
            ->push(['ok' => false, 'description' => 'Forbidden: bot was blocked by the user'], 403)]);

        $email = NotificationChannel::factory()->for($this->account)->create(['target' => 'budi@example.com']);
        $telegram = NotificationChannel::factory()->for($this->account)->telegram('987654321')->create();

        (new DeliverAlert($email->id, 'Disk full', 'Free some space.'))->handle(app(TelegramBot::class));
        (new DeliverAlert($telegram->id, 'Disk full', 'Free some space.'))->handle(app(TelegramBot::class));

        $sent = app('mailer')->getSymfonyTransport()->messages();
        $this->assertCount(1, $sent);
        $this->assertSame('[RAYXO server.example.net] Disk full', $sent[0]->getOriginalMessage()->getSubject());
        $this->assertNotNull($email->fresh()->last_sent_at);

        Http::assertSent(fn (HttpRequest $request) => $request['chat_id'] === '987654321'
            && str_contains($request['text'], 'Free some space.'));
        $this->assertNotNull($telegram->fresh()->last_sent_at);

        // The next one fails, and the channel says why.
        (new DeliverAlert($telegram->id, 'Disk full', 'Again.'))->handle(app(TelegramBot::class));
        $this->assertSame('Forbidden: bot was blocked by the user', $telegram->fresh()->last_error);

        $this->actingAs($this->account)
            ->get(route('notifications.index'))
            ->assertInertia(fn (Assert $page) => $page->where('channels.telegram.last_error', 'Forbidden: bot was blocked by the user'));
    }

    public function test_a_test_alert_goes_out_at_once()
    {
        // Sent at once, through the sync connection, which the fake would
        // otherwise only record.
        Queue::fakeExcept([DeliverAlert::class]);
        config(['mail.default' => 'array']);
        NotificationChannel::factory()->for($this->account)->create(['target' => 'budi@example.com']);

        $this->actingAs($this->account)->post(route('notifications.test', 'email'))->assertSessionHasNoErrors();

        // The mail itself is checked above.
        $this->assertNotNull(NotificationChannel::query()->sole()->last_sent_at);
        $this->actingAs($this->account)->post(route('notifications.test', 'telegram'))->assertNotFound();
    }

    public function test_a_website_over_its_limit_and_a_failed_certificate_send_alerts()
    {
        NotificationChannel::factory()->for($this->account)->create(['events' => ['quota_exceeded', 'ssl_failed']]);
        $website = Domain::factory()->for($this->account, 'account')->create(['name' => 'example.com', 'disk_limit_mb' => 100, 'disk_used_mb' => 150]);

        app(DomainLimitService::class)->check($website, null);

        Queue::assertPushed(DeliverAlert::class, fn (DeliverAlert $job) => $job->subject === 'The website example.com reached its disk limit');

        $website->forceFill(['ssl_status' => SslStatus::Pending])->save();
        $task = Task::query()->create(['user_id' => $this->account->id, 'action' => 'ssl.issue', 'payload' => ['username' => 'budi', 'domain' => 'example.com'], 'status' => TaskStatus::Failed]);
        $task->forceFill(['actor_id' => $this->account->id, 'error' => 'NXDOMAIN looking up A for example.com'])->save();
        event(new AgentTaskFinished($task));

        Queue::assertPushed(DeliverAlert::class, fn (DeliverAlert $job) => $job->subject === 'No certificate for example.com'
            && str_contains($job->body, 'NXDOMAIN'));
    }

    public function test_the_scheduled_check_alerts_about_services_the_disk_and_full_accounts()
    {
        NotificationChannel::factory()->for($this->admin)->create();
        $events = [['time' => '2026-11-13T01:00:00Z', 'unit' => 'nginx.service', 'label' => 'Nginx', 'outcome' => 'restarted', 'message' => 'was not running; started again']];
        $disk = ['mount' => '/', 'total_gb' => 100, 'used_gb' => 50];

        $this->mock(AgentClient::class, function (MockInterface $mock) use (&$events, &$disk): void {
            $mock->shouldReceive('call')->with('service.status', [], 30)->andReturnUsing(function () use (&$events): array {
                return ['events' => $events];
            });
            $mock->shouldReceive('call')->with('system.info', [], 30)->andReturnUsing(function () use (&$disk): array {
                return ['disk' => $disk];
            });
        });

        // The first check only learns what happened before.
        $this->artisan('rayxo:check-alerts')->assertSuccessful();
        Queue::assertNothingPushed();

        array_unshift($events, ['time' => '2026-11-13T02:00:00Z', 'unit' => 'mariadb.service', 'label' => 'MariaDB', 'outcome' => 'restart_failed', 'message' => 'Job failed']);
        $disk['used_gb'] = 95;
        $package = Package::factory()->create(['disk_mb' => 100]);
        $this->account->forceFill(['package_id' => $package->id])->save();
        $this->account->diskUsage()->create(['disk_kb' => 200 * 1024, 'inodes' => 10, 'measured_at' => now()]);

        $this->artisan('rayxo:check-alerts')->assertSuccessful();

        $subjects = Queue::pushed(DeliverAlert::class)->map(fn (DeliverAlert $job) => $job->subject)->all();
        $this->assertSame([
            'MariaDB stopped and could not be started again',
            'The server disk is 95% full',
            'Account budi used all of its disk space',
        ], $subjects);

        // Nothing new: nothing again.
        $this->artisan('rayxo:check-alerts')->assertSuccessful();
        Queue::assertPushed(DeliverAlert::class, 3);
    }

    /**
     * The code the panel sent to a channel, read from the queued job.
     */
    private function sentCode(NotificationChannel $channel): string
    {
        $code = null;

        Queue::assertPushed(SendVerificationCode::class, function (SendVerificationCode $job) use ($channel, &$code): bool {
            if ($job->channelId === $channel->id) {
                $code = $job->code;
            }

            return $code !== null;
        });

        return (string) $code;
    }

    /**
     * A six-digit code that is never equal to the given one.
     */
    private function otherCode(string $code): string
    {
        return str_pad((string) (((int) $code + 1) % 1000000), 6, '0', STR_PAD_LEFT);
    }
}
