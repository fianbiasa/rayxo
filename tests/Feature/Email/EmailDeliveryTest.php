<?php

namespace Tests\Feature\Email;

use App\Agent\AgentClient;
use App\Agent\AgentException;
use App\Agent\FakeAgentClient;
use App\Enums\MailDeliveryStatus;
use App\Models\MailDelivery;
use App\Models\MailMessage;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Cache;
use Inertia\Testing\AssertableInertia as Assert;
use Mockery\MockInterface;
use PHPUnit\Framework\Attributes\DataProvider;
use Tests\TestCase;

class EmailDeliveryTest extends TestCase
{
    use RefreshDatabase;

    private User $toko;

    private User $lain;

    protected function setUp(): void
    {
        parent::setUp();

        $this->app->instance(AgentClient::class, new FakeAgentClient);
        // What is in the database is what these tests look at.
        Cache::add('mail-trace.refreshed', true, 60);

        $this->toko = User::factory()->create(['username' => 'toko']);
        $this->lain = User::factory()->create(['username' => 'lain']);
    }

    public function test_an_account_sees_only_its_own_emails_newest_first()
    {
        $this->delivery(['sender_user_id' => $this->toko->id, 'recipient' => 'pertama@example.org', 'last_at' => now()->subHour()]);
        $this->delivery(['recipient_user_id' => $this->toko->id, 'recipient' => 'info@toko.test']);
        $this->delivery(['sender_user_id' => $this->lain->id, 'recipient' => 'rahasia@example.org']);
        $this->delivery(['recipient' => 'admin@example.org']);

        $this->assertSame(['info@toko.test', 'pertama@example.org'], $this->recipients($this->toko));
        $this->assertSame([], $this->recipients($this->toko, ['search' => 'rahasia']));
        $this->assertSame(['rahasia@example.org'], $this->recipients($this->lain));
    }

    public function test_the_admin_sees_every_email_with_its_accounts()
    {
        $this->delivery(
            ['sender_user_id' => $this->toko->id, 'recipient_user_id' => $this->lain->id, 'recipient' => 'bob@lain.test', 'folder' => 'Junk', 'relay' => 'host[private/dovecot-lmtp]'],
            ['login' => 'info@toko.test', 'client' => 'unknown[203.0.113.7]'],
        );

        $this->actingAs(User::factory()->admin()->create())
            ->get(route('admin.email-delivery.index'))
            ->assertOk()
            ->assertInertia(fn (Assert $page) => $page
                ->component('email-delivery/index')
                ->where('scope', 'admin')
                ->has('deliveries.data', 1)
                ->where('deliveries.data.0.direction', 'internal')
                ->where('deliveries.data.0.login', 'info@toko.test')
                ->where('deliveries.data.0.folder', 'Junk')
                ->where('deliveries.data.0.sender_account', 'toko')
                ->where('deliveries.data.0.recipient_account', 'lain'));
    }

    public function test_a_reseller_sees_the_emails_of_its_accounts_only()
    {
        $reseller = User::factory()->reseller()->create();
        $this->toko->forceFill(['owner_id' => $reseller->id])->save();

        $this->delivery(
            ['sender_user_id' => $this->toko->id, 'recipient_user_id' => $this->lain->id, 'recipient' => 'bob@lain.test'],
            ['username' => 'toko'],
        );
        $this->delivery(['recipient_user_id' => $this->lain->id, 'recipient' => 'rahasia@lain.test']);

        $this->actingAs($reseller)
            ->get(route('reseller.email-delivery.index'))
            ->assertOk()
            ->assertInertia(fn (Assert $page) => $page
                ->where('scope', 'reseller')
                ->has('deliveries.data', 1)
                ->where('deliveries.data.0.sender_account', 'toko')
                ->where('deliveries.data.0.script', true)
                ->where('deliveries.data.0.recipient_account', null));
    }

    public function test_each_page_is_for_its_own_role()
    {
        $reseller = User::factory()->reseller()->create();

        $this->get(route('email-delivery.index'))->assertRedirect(route('login'));
        $this->actingAs($this->toko)->get(route('admin.email-delivery.index'))->assertForbidden();
        $this->actingAs($this->toko)->get(route('reseller.email-delivery.index'))->assertForbidden();
        $this->actingAs($reseller)->get(route('admin.email-delivery.index'))->assertForbidden();
        $this->actingAs($reseller)->get(route('email-delivery.index'))->assertForbidden();
    }

    public function test_sender_and_recipient_do_not_learn_each_others_secrets()
    {
        $this->delivery([
            'sender_user_id' => $this->toko->id,
            'recipient_user_id' => $this->lain->id,
            'recipient' => 'bob@lain.test',
            'relay' => 'host[private/dovecot-lmtp]',
            'folder' => 'Arsip',
            'discarded' => true,
        ], ['login' => 'pegawai@toko.test', 'client' => 'unknown[203.0.113.7]', 'sender' => 'info@toko.test']);

        $this->row($this->toko, fn (Assert $page) => $page
            ->where('direction', 'sent')
            ->where('login', 'pegawai@toko.test')
            ->where('client', 'unknown[203.0.113.7]')
            ->where('folder', null)
            ->where('discarded', false)
            ->where('reason', 'The email is in the mailbox of the recipient.')
            ->where('recipient_account', null)
            ->etc());

        $this->row($this->lain, fn (Assert $page) => $page
            ->where('direction', 'received')
            ->where('sender', 'info@toko.test')
            ->where('login', null)
            ->where('client', null)
            ->where('script', false)
            ->where('sender_account', null)
            ->where('folder', 'Arsip')
            ->where('discarded', true)
            ->where('reason', 'A filter of the mailbox deleted the email.')
            ->etc());

        // Nor by searching for it.
        $this->assertSame([], $this->recipients($this->lain, ['search' => 'pegawai']));
    }

    public function test_the_sender_does_not_learn_where_a_forwarder_leads()
    {
        $this->delivery([
            'sender_user_id' => $this->toko->id,
            'forwarder_user_id' => $this->lain->id,
            'recipient' => 'pribadi@example.org',
            'original' => 'sales@lain.test',
            'status' => MailDeliveryStatus::Bounced,
            'code' => '5.2.2',
            'answer' => 'host mx.example.org said: 552 5.2.2 <pribadi@example.org> mailbox full',
        ], ['login' => 'info@toko.test']);

        $this->row($this->toko, fn (Assert $page) => $page
            ->where('recipient', 'sales@lain.test')
            ->where('original', null)
            ->where('relay', null)
            ->where('code', null)
            ->where('answer', null)
            ->where('reason', "The recipient's mailbox is full.")
            ->etc());
        $this->assertSame([], $this->recipients($this->toko, ['search' => 'pribadi']));
        $this->assertSame(['sales@lain.test'], $this->recipients($this->toko, ['search' => 'sales@lain']));

        $this->row($this->lain, fn (Assert $page) => $page
            ->where('direction', 'received')
            ->where('recipient_account', 'lain')
            ->where('recipient', 'pribadi@example.org')
            ->where('original', 'sales@lain.test')
            ->where('relay', 'mx.example.org[192.0.2.1]:25')
            ->etc());
        $this->assertSame(['pribadi@example.org'], $this->recipients($this->lain, ['search' => 'pribadi']));
    }

    public function test_a_forwarder_to_more_addresses_is_one_email_to_the_sender()
    {
        $message = MailMessage::factory()->create(['login' => 'info@toko.test']);

        foreach (['a@example.org' => MailDeliveryStatus::Bounced, 'b@example.org' => MailDeliveryStatus::Sent, 'c@example.org' => MailDeliveryStatus::Sent, 'd@example.org' => MailDeliveryStatus::Deferred] as $recipient => $status) {
            MailDelivery::factory()->for($message, 'message')->create([
                'sender_user_id' => $this->toko->id, 'forwarder_user_id' => $this->lain->id,
                'recipient' => $recipient, 'original' => 'sales@lain.test', 'status' => $status,
            ]);
        }

        // To an address of its own the account sees where each went.
        MailDelivery::factory()->for($message, 'message')->create(['sender_user_id' => $this->toko->id, 'forwarder_user_id' => $this->toko->id, 'recipient' => 'e@example.org', 'original' => 'semua@toko.test']);
        MailDelivery::factory()->for($message, 'message')->create(['sender_user_id' => $this->toko->id, 'forwarder_user_id' => $this->toko->id, 'recipient' => 'f@example.org', 'original' => 'semua@toko.test']);

        $this->assertSame(['f@example.org', 'e@example.org', 'sales@lain.test'], $this->recipients($this->toko));
        $this->assertSame([], $this->recipients($this->toko, ['status' => 'failed']));
        $this->assertCount(4, $this->recipients($this->lain));

        $this->actingAs($this->toko)->get(route('email-delivery.index', ['search' => 'sales@lain']))
            ->assertInertia(fn (Assert $page) => $page
                ->has('deliveries.data', 1)
                ->where('deliveries.data.0.status', 'sent')
                ->where('deliveries.data.0.reason', 'The email was delivered.'));
    }

    public function test_a_mailbox_that_also_passes_its_email_on_is_one_email_to_the_sender()
    {
        $message = MailMessage::factory()->create(['login' => 'info@toko.test']);
        $sent = ['sender_user_id' => $this->toko->id, 'relay' => 'host[private/dovecot-lmtp]'];

        MailDelivery::factory()->for($message, 'message')->create([...$sent, 'forwarder_user_id' => $this->lain->id, 'recipient' => 'pribadi@example.org', 'original' => 'bos@lain.test']);
        MailDelivery::factory()->for($message, 'message')->create([...$sent, 'recipient_user_id' => $this->lain->id, 'recipient' => 'bos@lain.test']);

        $this->row($this->toko, fn (Assert $page) => $page
            ->where('recipient', 'bos@lain.test')
            ->where('reason', 'The email is in the mailbox of the recipient.')
            ->etc());
        $this->assertCount(2, $this->recipients($this->lain));
    }

    public function test_emails_are_found_by_address_direction_result_and_period()
    {
        $this->delivery(['sender_user_id' => $this->toko->id, 'recipient' => 'a@example.org'], ['sender' => 'info@toko.test']);
        $this->delivery(['sender_user_id' => $this->toko->id, 'recipient' => 'b@example.org', 'status' => MailDeliveryStatus::Deferred], ['sender' => 'info@toko.test']);
        $this->delivery(['sender_user_id' => $this->toko->id, 'recipient' => 'c@example.org', 'status' => MailDeliveryStatus::Held], ['sender' => 'info@toko.test']);
        $this->delivery(['recipient_user_id' => $this->toko->id, 'recipient' => 'info@toko.test', 'status' => MailDeliveryStatus::Rejected, 'last_at' => now()->subDays(3)], ['sender' => 'orang@luar.example']);

        foreach ([
            [['search' => 'a@example'], ['a@example.org']],
            [['search' => 'luar.example'], ['info@toko.test']],
            [['direction' => 'received'], ['info@toko.test']],
            [['direction' => 'sent'], ['c@example.org', 'b@example.org', 'a@example.org']],
            [['status' => 'delivered'], ['a@example.org']],
            [['status' => 'waiting'], ['c@example.org', 'b@example.org']],
            [['status' => 'failed'], ['info@toko.test']],
            [['days' => 1, 'search' => 'info@toko.test', 'direction' => 'received'], []],
            [['days' => 7, 'status' => 'failed'], ['info@toko.test']],
        ] as [$filters, $expected]) {
            $this->assertSame($expected, $this->recipients($this->toko, $filters), json_encode($filters));
        }

        $this->actingAs($this->toko)->get(route('email-delivery.index', ['days' => 365]))->assertSessionHasErrors('days');
        $this->actingAs($this->toko)->get(route('email-delivery.index', ['status' => 'x']))->assertSessionHasErrors('status');
    }

    public function test_the_admin_also_finds_emails_by_mailbox_account_and_queue_id()
    {
        $admin = User::factory()->admin()->create();
        $this->delivery(['recipient' => 'a@example.org'], ['login' => 'pegawai@toko.test', 'queue_id' => 'AB12CD34EF']);
        $this->delivery(['recipient' => 'b@example.org'], ['username' => 'toko']);

        $this->assertSame(['a@example.org'], $this->recipients($admin, ['search' => 'pegawai'], 'admin.email-delivery.index'));
        $this->assertSame(['a@example.org'], $this->recipients($admin, ['search' => 'AB12CD34EF'], 'admin.email-delivery.index'));
        $this->assertSame(['b@example.org', 'a@example.org'], $this->recipients($admin, ['search' => 'toko'], 'admin.email-delivery.index'));
    }

    public function test_opening_the_page_reads_what_is_new()
    {
        Cache::forget('mail-trace.refreshed');
        $agent = $this->app->instance(AgentClient::class, new FakeAgentClient);
        $admin = User::factory()->admin()->create();

        $this->assertCount(2, $this->recipients($admin, [], 'admin.email-delivery.index'));
        $this->assertCount(1, $agent->calls());

        // Not again right away.
        $this->recipients($admin, [], 'admin.email-delivery.index');
        $this->assertCount(1, $agent->calls());
    }

    public function test_the_page_shows_what_it_has_when_the_agent_does_not_answer()
    {
        Cache::forget('mail-trace.refreshed');
        $this->mock(AgentClient::class, fn (MockInterface $mock) => $mock
            ->shouldReceive('call')->once()->andThrow(new AgentException('agent is not running')));
        $this->delivery(['recipient_user_id' => $this->toko->id, 'recipient' => 'info@toko.test']);

        $this->assertSame(['info@toko.test'], $this->recipients($this->toko));
    }

    #[DataProvider('answers')]
    public function test_answers_are_explained_in_plain_words(string $status, string $code, string $answer, ?string $reason, string $relay = 'mx.example.org[192.0.2.1]:25')
    {
        $this->delivery(['sender_user_id' => $this->toko->id, 'relay' => $relay, 'status' => $status, 'code' => $code, 'answer' => $answer]);

        $this->row($this->toko, fn (Assert $page) => $page->where('reason', $reason)->etc());
    }

    /**
     * @return iterable<string, array{0: string, 1: string, 2: string, 3: string|null, 4?: string}>
     */
    public static function answers(): iterable
    {
        yield 'unknown user' => ['bounced', '5.1.1', "host gmail-smtp-in.l.google.com[142.250.4.26] said: 550-5.1.1 The email account that you tried to reach does not exist. Please try double-checking the recipient's email address (in reply to RCPT TO command)", "The recipient's address does not exist. Check its spelling."];
        yield 'full' => ['deferred', '4.2.2', "host mx said: 452-4.2.2 The recipient's inbox is out of storage space.", "The recipient's mailbox is full."];
        yield 'not authenticated' => ['bounced', '5.7.26', 'host gmail said: 550-5.7.26 Your email has been blocked because the sender is unauthenticated. Gmail requires all senders to authenticate with either SPF or DKIM.', "The other mail server could not confirm that the email really comes from the sender's domain. Check the domain's SPF, DKIM and DMARC records."];
        yield 'block list' => ['bounced', '5.7.1', 'host mx said: 554 5.7.1 Service unavailable; Client host [192.0.2.1] blocked using zen.spamhaus.org', "The other mail server does not trust this server's IP address, for example because it is on a block list. The administrator can ask for it to be removed."];
        yield 'spam' => ['bounced', '5.7.1', 'host mx said: 550 5.7.1 Message contains spam', 'The other mail server refused the email because it looks like spam.'];
        yield 'greylisting' => ['deferred', '4.7.1', 'host mx said: 451 4.7.1 Greylisting in action, please come back later', 'The mail server asks to try again later.'];
        yield 'silent server' => ['deferred', '4.4.1', 'connect to mx.example.org[192.0.2.1]:25: Connection timed out', "The recipient's mail server does not answer."];
        yield 'no such domain' => ['bounced', '5.4.4', 'Host or domain name not found. Name service error for name=example.invalid type=A: Host not found', "The recipient's domain does not exist or has no mail server. Check its spelling."];
        yield 'takes no mail' => ['bounced', '5.1.0', 'Domain example.org does not accept mail (nullMX)', "The recipient's domain does not take email."];
        yield 'too large' => ['bounced', '5.3.4', 'message size 60000000 exceeds size limit 26214400 of server mx', 'The email is too large.'];
        yield 'loop' => ['bounced', '5.4.6', 'mail forwarding loop for info@toko.test', 'The email goes in circles: a forwarder leads back to where it came from.'];
        yield 'daily limit of a mailbox' => ['postponed', '4.7.1', 'Daily sending limit reached; the message will be sent later', 'The daily send limit was reached, so the email was not accepted. Send it again later.'];
        yield 'daily limit of a script' => ['held', '4.7.1', 'Daily sending limit reached; the message will be sent later', 'This account reached its daily send limit. The email goes out by itself once there is room again.'];
        yield 'someone else as sender' => ['rejected', '5.7.1', '<x@example.org>: Sender address rejected: not owned by user info@toko.test', "The mail app signed in as one address but sent as another. Use the mailbox's own address as the sender."];
        yield 'a domain here without email' => ['rejected', '5.7.1', '<x@example.net>: Relay access denied', "The recipient's domain does not receive email on this server. To receive it here, create an email account or forwarder on that domain first. If another service receives its email, check that its MX records point there."];
        yield 'a mail app that does not sign in' => ['rejected', '5.7.1', '<unknown[192.0.2.66]>: Client host rejected: Access denied', 'The mail app or website did not sign in. Ports 465 and 587 only take email after signing in with an email account.'];
        yield 'a sender on a block list' => ['rejected', '5.7.1', 'Service unavailable; Client host [192.0.2.66] blocked using zen.spamhaus.org', 'This server does not accept email from the sending server because it is on a block list.'];
        yield 'a domain the other server does not have' => ['bounced', '5.7.1', 'host relay.example.org[192.0.2.1] said: 554 5.7.1 <x@example.net>: Relay access denied (in reply to RCPT TO command)', "The other mail server does not take email for the recipient's domain. That domain's MX record may be wrong."];
        yield 'a domain Microsoft does not have' => ['bounced', '5.7.54', 'host mx said: 550 5.7.54 SMTP; Unable to relay recipient in non-accepted domain', "The other mail server does not take email for the recipient's domain. That domain's MX record may be wrong."];
        yield 'a server named relay' => ['bounced', '5.7.1', 'host relay.example.org[192.0.2.1] said: 550 5.7.1 Message contains spam', 'The other mail server refused the email because it looks like spam.'];
        yield 'spam refused here' => ['rejected', '5.7.1', 'Spam message rejected', 'This server refused the email because it looks like spam.'];
        yield 'accepted elsewhere' => ['sent', '2.0.0', '250 OK', 'The other mail server accepted the email. If the recipient does not see it, it may be in their spam folder.'];
        yield 'to a Linux user' => ['sent', '2.0.0', 'delivered to mailbox', 'The email is in the mail file of the Linux user (/var/mail) on this server, not in a mailbox.', 'local'];
        yield 'a program in .forward' => ['bounced', '5.7.1', 'mail to command is restricted', 'A .forward file can pass email on to an address only, not to a program or a file.', 'local'];
        yield 'passed on by a Linux user' => ['sent', '2.0.0', 'forwarded as 9BD822532A', 'The email was passed on to another address.', 'local'];
        yield 'anything else' => ['bounced', '5.0.0', 'host mx said: 550 Administrative prohibition', null];
    }

    /**
     * @param  array<string, mixed>  $delivery
     * @param  array<string, mixed>  $message
     */
    private function delivery(array $delivery, array $message = []): MailDelivery
    {
        return MailDelivery::factory()->for(MailMessage::factory()->state($message), 'message')->create($delivery);
    }

    /**
     * The recipients the page lists.
     *
     * @param  array<string, mixed>  $filters
     * @return list<string>
     */
    private function recipients(User $user, array $filters = [], string $route = 'email-delivery.index'): array
    {
        $recipients = [];

        $this->actingAs($user)
            ->get(route($route, $filters))
            ->assertOk()
            ->assertInertia(function (Assert $page) use (&$recipients): void {
                $recipients = array_column($page->toArray()['props']['deliveries']['data'], 'recipient');
            });

        return $recipients;
    }

    /**
     * Look at the only email an account sees.
     */
    private function row(User $user, callable $check): void
    {
        $this->actingAs($user)
            ->get(route('email-delivery.index'))
            ->assertOk()
            ->assertInertia(fn (Assert $page) => $page->has('deliveries.data', 1)->has('deliveries.data.0', $check));
    }
}
