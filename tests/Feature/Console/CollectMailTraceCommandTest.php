<?php

namespace Tests\Feature\Console;

use App\Agent\AgentClient;
use App\Agent\AgentException;
use App\Enums\MailDeliveryStatus;
use App\Models\Domain;
use App\Models\MailDelivery;
use App\Models\MailMessage;
use App\Models\Setting;
use App\Models\User;
use App\Services\MailTraceService;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Mockery\MockInterface;
use Tests\TestCase;

class CollectMailTraceCommandTest extends TestCase
{
    use RefreshDatabase;

    private const CURSOR = 's=3f1ae8097b134f4f8a2ca250673528ea;i=abc;b=97a9f4284b61483d80b52bcfff5b956a;m=e639f131;t=662cf309ceb4e;x=52b7f60a1';

    private User $toko;

    private User $lain;

    protected function setUp(): void
    {
        parent::setUp();

        config(['app.url' => 'https://panel.example.test:2222']);

        $this->toko = User::factory()->create(['username' => 'toko', 'created_at' => now()->subMonth()]);
        $this->lain = User::factory()->create(['username' => 'lain', 'created_at' => now()->subMonth()]);
        Domain::factory()->for($this->toko, 'account')->create(['name' => 'toko.test', 'created_at' => now()->subMonth()]);
        Domain::factory()->for($this->lain, 'account')->create(['name' => 'lain.test', 'created_at' => now()->subMonth()]);
    }

    public function test_an_email_belongs_to_who_signed_in_and_to_who_has_the_recipient()
    {
        $this->collect([
            $this->message('A000000001', [
                $this->delivery('bob@lain.test', ['folder' => 'INBOX']),
                $this->delivery('x@example.org', ['original' => 'sales@lain.test', 'status' => 'bounced', 'code' => '5.1.1']),
            ], ['login' => 'info@toko.test', 'sender' => 'info@toko.test']),
            // Made up by someone outside: it proves nothing about toko.
            $this->message('A000000002', [$this->delivery('Bob@LAIN.test')], ['sender' => 'info@toko.test']),
            // To the Linux user of an account.
            $this->message('A000000003', [$this->delivery('toko@panel.example.test')], ['user' => 'lain', 'sender' => 'lain@panel.example.test']),
            // Of the server itself.
            $this->message('A000000004', [$this->delivery('admin@example.org')], ['login' => 'rayxo@panel.example.test', 'sender' => 'rayxo@panel.example.test']),
        ]);

        $owners = MailDelivery::query()->orderBy('id')->get()
            ->map(fn (MailDelivery $delivery): array => [$delivery->sender_user_id, $delivery->recipient_user_id, $delivery->forwarder_user_id])
            ->all();

        $this->assertSame([
            [$this->toko->id, $this->lain->id, null],
            [$this->toko->id, null, $this->lain->id],
            [null, $this->lain->id, null],
            [$this->lain->id, $this->toko->id, null],
            [null, null, null],
        ], $owners);

        $this->assertSame('INBOX', MailDelivery::query()->firstOrFail()->folder);
        $this->assertSame('info@toko.test', MailMessage::query()->firstOrFail()->login);
    }

    public function test_an_email_from_before_the_account_had_the_domain_is_not_shown_to_it()
    {
        Domain::query()->where('name', 'toko.test')->update(['created_at' => now()->subDay()]);

        $this->collect([
            $this->message('A000000001', [$this->delivery('info@toko.test', ['at' => now()->subDays(2)->getTimestamp()])]),
            $this->message('A000000002', [$this->delivery('info@toko.test')]),
        ]);

        $this->assertSame([null, $this->toko->id], MailDelivery::query()->orderBy('id')->pluck('recipient_user_id')->all());
    }

    public function test_a_later_report_goes_on_with_the_same_email()
    {
        $this->collect([$this->message('A000000001', [
            $this->delivery('x@example.org', ['status' => 'deferred', 'code' => '4.4.1', 'answer' => 'timed out']),
        ], ['finished' => false, 'login' => 'info@toko.test'])]);

        $this->collect([[
            ...$this->message('A000000001', [$this->delivery('x@example.org', ['attempts' => 2])]),
            'started' => false, 'sender' => null, 'message_id' => '', 'size' => 0, 'client' => '',
        ]]);

        $message = MailMessage::query()->with('deliveries')->sole();
        $delivery = $message->deliveries->sole();

        $this->assertTrue($message->finished);
        $this->assertSame('orang@luar.example', $message->sender);
        $this->assertSame(2048, $message->size);
        $this->assertSame(MailDeliveryStatus::Sent, $delivery->status);
        $this->assertSame(3, $delivery->attempts);
        $this->assertSame('250 OK', $delivery->answer);
        $this->assertSame($this->toko->id, $delivery->sender_user_id);

        // Postfix gives the ID to another email.
        $this->collect([$this->message('A000000001', [$this->delivery('info@toko.test')])]);

        $this->assertSame(2, MailMessage::query()->count());
    }

    public function test_who_sent_an_email_is_known_when_the_report_before_had_it()
    {
        $begun = ['finished' => false, 'sender' => null, 'message_id' => '', 'size' => 0];

        $this->collect([
            $this->message('4dQYbz1Jmxz5Hg', [], [...$begun, 'login' => 'info@toko.test']),
            $this->message('4dQYc12mTFz5Hh', [], [...$begun, 'client' => '', 'user' => 'toko']),
            $this->message('4dQYc34bQwz5Hj', [], [...$begun, 'client' => '', 'user' => 'toko']),
        ]);

        $rest = ['started' => false, 'client' => ''];

        $this->collect([
            $this->message('4dQYbz1Jmxz5Hg', [$this->delivery('x@example.org')], $rest),
            $this->message('4dQYc12mTFz5Hh', [$this->delivery('y@example.org')], $rest),
            // The agent does not know that a script sent it.
            $this->message('4dQYc34bQwz5Hj', [$this->delivery('z@example.org', ['status' => 'postponed', 'answer' => 'Daily sending limit reached'])], $rest),
        ]);

        $this->assertSame(
            [[$this->toko->id, 'sent'], [$this->toko->id, 'sent'], [$this->toko->id, 'held']],
            MailDelivery::query()->orderBy('id')->get()->map(fn (MailDelivery $delivery): array => [$delivery->sender_user_id, $delivery->status->value])->all(),
        );
        $this->assertSame(3, MailMessage::query()->count());
    }

    public function test_an_email_does_not_go_on_with_a_connection_that_broke_off()
    {
        $begun = ['finished' => false, 'sender' => null, 'message_id' => '', 'size' => 0, 'login' => 'info@toko.test'];
        $long = '4dQYbz1Jmxz5Hg';

        // Postfix uses short IDs again, long ones never.
        $this->collect([$this->message('A000000001', [], $begun), $this->message($long, [], $begun)]);
        $this->travel(2)->hours();
        $this->collect([
            $this->message('A000000001', [$this->delivery('bob@lain.test')], ['started' => false, 'client' => '', 'sender' => '']),
            $this->message($long, [$this->delivery('x@example.org')], ['started' => false, 'client' => '']),
        ]);

        $this->assertSame(
            ['bob@lain.test' => null, 'x@example.org' => $this->toko->id],
            MailDelivery::query()->pluck('sender_user_id', 'recipient')->all(),
        );
    }

    public function test_an_email_whose_refusal_is_not_new_still_goes_on_to_the_others()
    {
        $refused = $this->delivery('salah@example.org', ['status' => 'rejected', 'answer' => 'User unknown']);
        $sent = ['login' => 'info@toko.test', 'sender' => 'info@toko.test', 'finished' => false];

        $this->collect([$this->message('4dQYbz1Jmxz5Hg', [$refused], [...$sent, 'finished' => true])]);
        $this->collect([$this->message('4dQYc12mTFz5Hh', [$refused], $sent)]);
        $this->collect([$this->message('4dQYc12mTFz5Hh', [$this->delivery('x@example.org')], ['started' => false])]);

        $this->assertSame(
            ['salah@example.org' => $this->toko->id, 'x@example.org' => $this->toko->id],
            MailDelivery::query()->pluck('sender_user_id', 'recipient')->all(),
        );
        $this->assertSame(2, MailDelivery::query()->where('recipient', 'salah@example.org')->sole()->attempts);
    }

    public function test_an_email_that_was_given_up_on_or_deleted_ends()
    {
        $deferred = ['status' => 'deferred', 'code' => '4.4.1'];

        $this->collect([
            $this->message('A000000001', [$this->delivery('x@example.org', $deferred), $this->delivery('y@example.org')], ['finished' => false]),
            $this->message('A000000002', [$this->delivery('z@example.org', $deferred)], ['finished' => false]),
        ]);

        $end = ['started' => false, 'finished' => true, 'sender' => null, 'message_id' => '', 'size' => 0, 'client' => ''];

        $this->collect([
            $this->message('A000000001', [], [...$end, 'expired' => true]),
            $this->message('A000000002', [], [...$end, 'deleted' => true]),
            // Not known here.
            $this->message('A000000003', [], [...$end, 'deleted' => true]),
        ]);

        $this->assertSame(
            ['x@example.org' => MailDeliveryStatus::Bounced, 'y@example.org' => MailDeliveryStatus::Sent, 'z@example.org' => MailDeliveryStatus::Deleted],
            MailDelivery::query()->get()->mapWithKeys(fn (MailDelivery $delivery): array => [$delivery->recipient => $delivery->status])->all(),
        );
        $this->assertSame(2, MailMessage::query()->where('finished', true)->count());
    }

    public function test_refused_email_is_kept_for_who_it_concerns_only()
    {
        $refused = ['status' => 'rejected', 'code' => '5.7.1', 'answer' => 'Refused', 'relay' => ''];

        $this->collect([
            // Someone looks for a server that sends for them.
            $this->message('', [$this->delivery('x@example.org', $refused)]),
            $this->message('', [$this->delivery('info@toko.test', $refused)]),
            // Never left the account it came from.
            $this->message('', [$this->delivery('bob@lain.test', $refused)], ['login' => 'info@toko.test']),
        ]);

        $this->assertSame(
            [[null, $this->toko->id], [$this->toko->id, null]],
            MailDelivery::query()->orderBy('id')->get()->map(fn (MailDelivery $delivery): array => [$delivery->sender_user_id, $delivery->recipient_user_id])->all(),
        );
        $this->assertSame(2, MailMessage::query()->count());
    }

    public function test_the_same_refusal_again_is_counted_not_kept()
    {
        $refused = fn (string $answer, int $minutes): array => ['status' => 'rejected', 'answer' => $answer, 'at' => now()->subMinutes($minutes)->getTimestamp()];

        $this->collect([$this->message('', [$this->delivery('info@toko.test', $refused('User unknown', 30))])]);
        $this->collect([
            $this->message('', [$this->delivery('info@toko.test', $refused('User unknown', 5))]),
            $this->message('', [$this->delivery('info@toko.test', $refused('Too large', 4))]),
            $this->message('', [$this->delivery('info@toko.test', $refused('User unknown', 3))], ['sender' => 'lain@luar.example']),
        ]);

        $this->assertSame([2, 1, 1], MailDelivery::query()->orderBy('id')->pluck('attempts')->all());
        $this->assertSame(3, MailMessage::query()->count());
        $this->assertTrue(MailDelivery::query()->orderBy('id')->firstOrFail()->last_at->greaterThan(now()->subMinutes(6)));
    }

    public function test_an_email_that_arrived_after_a_refusal_stays_delivered()
    {
        $later = $this->delivery('info@toko.test', ['status' => 'postponed', 'code' => '4.7.1', 'answer' => 'Try later']);

        $this->collect([$this->message('4dQYbz1Jmxz5Hg', [$later], ['finished' => false])]);
        $this->collect([$this->message('4dQYbz1Jmxz5Hg', [$this->delivery('info@toko.test')], ['started' => false])]);
        $this->collect([$this->message('', [$later])]);

        $this->assertSame(['sent', 'postponed'], MailDelivery::query()->orderBy('id')->get()->map(fn (MailDelivery $delivery): string => $delivery->status->value)->all());
    }

    public function test_email_held_back_by_the_send_limit_shows_until_it_goes_out()
    {
        $held = ['status' => 'held', 'code' => '4.7.1', 'answer' => 'Daily sending limit reached; the message will be sent later'];
        $script = ['user' => 'toko', 'sender' => 'info@toko.test'];

        // Postfix tries it every minute, each time with another ID.
        $this->collect([
            $this->message('A000000001', [$this->delivery('x@example.org', $held)], $script),
            $this->message('A000000002', [$this->delivery('x@example.org', $held)], $script),
            $this->message('A000000003', [$this->delivery('y@example.org', $held)], $script),
        ]);

        $this->assertSame(['x@example.org' => 2, 'y@example.org' => 1], MailDelivery::query()->pluck('attempts', 'recipient')->all());

        $this->collect([$this->message('A000000004', [$this->delivery('x@example.org')], $script)]);

        $this->assertSame(
            ['x@example.org' => 'sent', 'y@example.org' => 'held'],
            MailDelivery::query()->get()->mapWithKeys(fn (MailDelivery $delivery): array => [$delivery->recipient => $delivery->status->value])->sortKeys()->all(),
        );

        // The administrator deleted the other: it is no longer tried.
        $this->travel(2)->hours();
        $this->collect([]);

        $this->assertSame(MailDeliveryStatus::Deleted, MailDelivery::query()->where('recipient', 'y@example.org')->sole()->status);
    }

    public function test_addresses_that_are_tried_by_the_thousands_do_not_fill_the_panel()
    {
        $messages = [];

        for ($i = 0; $i < 2005; $i++) {
            $messages[] = $this->message('', [$this->delivery("nama{$i}@toko.test", ['status' => 'rejected', 'answer' => 'User unknown'])]);
        }

        $messages[] = $this->message('', [$this->delivery('nama@lain.test', ['status' => 'rejected', 'answer' => 'User unknown'])]);
        // What toko itself sent does not suffer from it.
        $messages[] = $this->message('', [$this->delivery('x@example.org', ['status' => 'rejected', 'answer' => 'User unknown'])], ['login' => 'info@toko.test']);
        $messages[] = $this->message('A000000001', [$this->delivery('info@toko.test')]);

        $this->collect($messages);

        $this->assertSame(2001, MailDelivery::query()->where('recipient_user_id', $this->toko->id)->count());
        $this->assertSame(1, MailDelivery::query()->where('recipient_user_id', $this->lain->id)->count());
        $this->assertSame(1, MailDelivery::query()->where('sender_user_id', $this->toko->id)->count());
    }

    public function test_an_account_with_very_many_emails_leaves_those_of_the_others()
    {
        $first = MailDelivery::factory()->create(['recipient_user_id' => $this->lain->id]);
        $message = MailMessage::factory()->create();

        foreach (array_chunk(range(1, 50_003), 2000) as $numbers) {
            MailDelivery::query()->insert(array_map(fn (int $number): array => [
                'mail_message_id' => $message->id, 'recipient_user_id' => $this->toko->id,
                'recipient' => "nama{$number}@toko.test", 'status' => 'sent', 'last_at' => now(),
            ], $numbers));
        }

        $this->collect([]);

        $this->assertModelExists($first);
        $this->assertSame(50_000, MailDelivery::query()->where('recipient_user_id', $this->toko->id)->count());
        $this->assertFalse(MailDelivery::query()->where('recipient', 'nama3@toko.test')->exists());
        $this->assertTrue(MailDelivery::query()->where('recipient', 'nama4@toko.test')->exists());
    }

    public function test_emails_that_are_gone_do_not_count_against_the_others()
    {
        $first = MailDelivery::factory()->create(['recipient_user_id' => $this->lain->id]);
        $last = MailDelivery::factory()->create(['id' => $first->id + 1_000_000, 'recipient_user_id' => $this->toko->id]);

        $this->collect([]);

        $this->assertModelExists($first);
        $this->assertModelExists($last);
    }

    public function test_connections_that_break_off_do_not_fill_the_panel()
    {
        $first = MailMessage::factory()->create(['sender' => null]);
        $second = MailMessage::factory()->create();
        $known = MailDelivery::factory()->create()->message;

        foreach (array_chunk(range(1, 20_000), 2000) as $numbers) {
            MailMessage::query()->insert(array_map(fn (int $number): array => ['queue_id' => "4dQYz{$number}", 'sent_at' => now()], $numbers));
        }

        $this->collect([]);

        $this->assertModelMissing($first);
        $this->assertModelMissing($second);
        $this->assertModelExists($known);
        $this->assertSame(20_001, MailMessage::query()->count());
    }

    public function test_a_report_another_process_kept_already_is_not_kept_twice()
    {
        $this->mock(AgentClient::class, fn (MockInterface $mock) => $mock->shouldReceive('call')->once()->andReturnUsing(function (): array {
            Setting::query()->where('key', MailTraceService::CURSOR_SETTING)->update(['value' => json_encode('further')]);

            return ['messages' => [$this->message('A000000001', [$this->delivery('info@toko.test')])], 'cursor' => self::CURSOR, 'complete' => true];
        }));

        $this->artisan('rayxo:collect-mail-trace')->assertSuccessful();

        $this->assertSame(0, MailMessage::query()->count());
        $this->assertSame('further', Setting::query()->where('key', MailTraceService::CURSOR_SETTING)->value('value'));
    }

    public function test_each_read_starts_where_the_last_one_stopped()
    {
        $asked = [];

        $this->mock(AgentClient::class, function (MockInterface $mock) use (&$asked): void {
            $mock->shouldReceive('call')->andReturnUsing(function (string $method, array $params) use (&$asked): array {
                $this->assertSame('mail.trace', $method);
                $asked[] = $params;

                return ['messages' => [], 'cursor' => self::CURSOR, 'complete' => count($asked) > 1];
            });
        });

        $this->artisan('rayxo:collect-mail-trace')->assertSuccessful();

        $this->assertSame([['cursor' => '', 'days' => 30], ['cursor' => self::CURSOR, 'days' => 30]], $asked);
        $this->assertSame(self::CURSOR, Setting::query()->where('key', MailTraceService::CURSOR_SETTING)->value('value'));
    }

    public function test_an_agent_that_does_not_answer_fails_the_command_and_keeps_the_cursor()
    {
        Setting::query()->create(['key' => MailTraceService::CURSOR_SETTING, 'value' => self::CURSOR]);

        $this->mock(AgentClient::class, fn (MockInterface $mock) => $mock
            ->shouldReceive('call')->twice()->andThrow(new AgentException('agent is not running')));

        $this->artisan('rayxo:collect-mail-trace')->assertFailed();
        // The lock of a read that failed does not keep the next one out.
        $this->artisan('rayxo:collect-mail-trace')->assertFailed();

        $this->assertSame(self::CURSOR, Setting::query()->where('key', MailTraceService::CURSOR_SETTING)->value('value'));
    }

    public function test_an_email_the_database_does_not_take_does_not_hold_up_the_others()
    {
        $broken = $this->toko->id + 1000;
        MailDelivery::creating(function (MailDelivery $delivery) use ($broken): void {
            if ($delivery->recipient === 'rusak@toko.test') {
                $delivery->recipient_user_id = $broken;
            }
        });

        $this->collect([
            $this->message('A000000001', [$this->delivery('rusak@toko.test')]),
            $this->message('A000000002', [$this->delivery('info@toko.test')]),
        ]);

        $this->assertSame(['A000000002'], MailMessage::query()->pluck('queue_id')->all());
        $this->assertSame(self::CURSOR, Setting::query()->where('key', MailTraceService::CURSOR_SETTING)->value('value'));
    }

    public function test_what_is_too_old_is_forgotten()
    {
        $old = MailDelivery::factory()->for(MailMessage::factory()->state(['sent_at' => now()->subDays(31)]), 'message')->create(['last_at' => now()->subDays(31)]);
        $tried = MailDelivery::factory()->for(MailMessage::factory()->state(['sent_at' => now()->subDays(31)]), 'message')->create(['last_at' => now()->subDays(29)]);
        $forgotten = $old->message;
        $empty = MailMessage::factory()->create(['sent_at' => now()->subDays(2)]);
        $starting = MailMessage::factory()->create();

        $this->collect([]);

        $this->assertModelMissing($old);
        $this->assertModelMissing($forgotten);
        $this->assertModelExists($tried);
        $this->assertModelExists($tried->message);
        $this->assertModelMissing($empty);
        $this->assertModelExists($starting);
    }

    public function test_the_trace_stays_for_the_administrator_when_an_account_is_deleted()
    {
        $delivery = MailDelivery::factory()->create(['sender_user_id' => $this->toko->id]);

        $this->toko->delete();

        $this->assertNull($delivery->refresh()->sender_user_id);
    }

    /**
     * Have the command read one report with these messages.
     *
     * @param  list<array<string, mixed>>  $messages
     */
    private function collect(array $messages): void
    {
        $this->mock(AgentClient::class, fn (MockInterface $mock) => $mock
            ->shouldReceive('call')->once()->andReturn(['messages' => $messages, 'cursor' => self::CURSOR, 'complete' => true]));

        $this->artisan('rayxo:collect-mail-trace')->assertSuccessful();
    }

    /**
     * An email as the agent reports it, from another server unless told
     * otherwise.
     *
     * @param  list<array<string, mixed>>  $deliveries
     * @param  array<string, mixed>  $values
     * @return array<string, mixed>
     */
    private function message(string $queueId, array $deliveries, array $values = []): array
    {
        return [
            'queue_id' => $queueId, 'at' => now()->getTimestamp(), 'started' => true, 'finished' => true, 'expired' => false,
            'deleted' => false, 'client' => 'mail.luar.example[198.51.100.4]', 'login' => '', 'user' => '',
            'message_id' => '<1@luar.example>', 'sender' => 'orang@luar.example', 'size' => 2048,
            'deliveries' => $deliveries, ...$values,
        ];
    }

    /**
     * @param  array<string, mixed>  $values
     * @return array<string, mixed>
     */
    private function delivery(string $recipient, array $values = []): array
    {
        return [
            'recipient' => $recipient, 'original' => '', 'status' => 'sent', 'code' => '2.0.0', 'relay' => 'mx.example.org[192.0.2.1]:25',
            'answer' => '250 OK', 'folder' => '', 'discarded' => false, 'at' => now()->getTimestamp(), 'attempts' => 1, ...$values,
        ];
    }
}
