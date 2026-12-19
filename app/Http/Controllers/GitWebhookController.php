<?php

namespace App\Http\Controllers;

use App\Enums\AccountStatus;
use App\Enums\GitDeployTrigger;
use App\Models\GitRepository;
use App\Services\GitDeployService;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Validation\ValidationException;

/**
 * The webhook a Git server calls when a branch is pushed to:
 * /api/git/webhook/<token>. A delivery must be signed with the repository's
 * webhook secret, as GitHub, Gitea, Forgejo, Gogs and Bitbucket sign theirs
 * (an HMAC-SHA256 of the body), or carry it as GitLab's token. Only a push to
 * the repository's branch deploys; a ping is answered, other events and
 * other branches are ignored.
 */
class GitWebhookController extends Controller
{
    /**
     * The biggest delivery body taken: a push of many commits is still far
     * below it.
     */
    private const MAX_BODY = 5 * 1024 * 1024;

    public function __construct(private GitDeployService $git) {}

    public function __invoke(Request $request, string $token): JsonResponse
    {
        $repository = preg_match('/^[A-Za-z0-9]{32,64}$/D', $token) === 1
            ? GitRepository::query()->where('webhook_token', $token)->with('account')->first()
            : null;

        if ($repository === null) {
            return $this->reply(404, 'There is no webhook at this address.');
        }

        $body = $request->getContent();

        if (strlen($body) > self::MAX_BODY) {
            return $this->reply(413, 'The delivery is too big.');
        }

        if (! $this->signed($request, $body, $repository->webhook_secret)) {
            return $this->reply(403, 'The delivery is not signed with the webhook secret.');
        }

        $event = $this->event($request);

        if ($event === 'ping') {
            return $this->reply(200, 'The webhook works.');
        }

        if ($event !== 'push') {
            return $this->reply(202, 'Only pushes deploy; this event is ignored.');
        }

        $payload = $this->payload($request, $body);
        $branch = $this->pushedBranch($payload);

        if ($branch === null) {
            return $this->reply(202, 'The push is not to a branch, or it deleted one; nothing to deploy.');
        }

        if ($branch !== $repository->branch) {
            return $this->reply(202, "The push is to {$branch}, not to {$repository->branch}; nothing to deploy.");
        }

        if ($repository->account->status !== AccountStatus::Active) {
            return $this->reply(403, 'The account is suspended.');
        }

        try {
            $result = $this->git->deploy($repository, GitDeployTrigger::Webhook, null);
        } catch (ValidationException $exception) {
            return $this->reply(409, (string) collect($exception->errors())->flatten()->first());
        }

        return $this->reply(202, $result === 'merged'
            ? 'A deploy is running; the branch deploys again when it is done.'
            : 'The branch is being deployed.');
    }

    /**
     * Whether the delivery proves it knows the secret: a signature of the
     * body (sha256=<hex> as GitHub and Bitbucket send it, plain hex as
     * Gitea, Forgejo and Gogs do) or GitLab's token.
     */
    private function signed(Request $request, string $body, string $secret): bool
    {
        $expected = hash_hmac('sha256', $body, $secret);

        foreach (['X-Hub-Signature-256', 'X-Hub-Signature'] as $header) {
            $value = (string) $request->header($header, '');

            if (str_starts_with($value, 'sha256=')) {
                return hash_equals($expected, strtolower(substr($value, 7)));
            }
        }

        foreach (['X-Gitea-Signature', 'X-Forgejo-Signature', 'X-Gogs-Signature'] as $header) {
            $value = (string) $request->header($header, '');

            if ($value !== '') {
                return hash_equals($expected, strtolower($value));
            }
        }

        $token = (string) $request->header('X-Gitlab-Token', '');

        return $token !== '' && hash_equals($secret, $token);
    }

    /**
     * The event as the Git server names it: push, ping or another one. A
     * delivery that names none is taken for a push.
     */
    private function event(Request $request): string
    {
        $github = strtolower((string) ($request->header('X-GitHub-Event') ?? $request->header('X-Gitea-Event') ?? $request->header('X-Forgejo-Event') ?? $request->header('X-Gogs-Event') ?? ''));

        if ($github !== '') {
            return $github;
        }

        $gitlab = strtolower((string) $request->header('X-Gitlab-Event', ''));

        if ($gitlab !== '') {
            return $gitlab === 'push hook' ? 'push' : $gitlab;
        }

        $bitbucket = strtolower((string) $request->header('X-Event-Key', ''));

        if ($bitbucket !== '') {
            return match ($bitbucket) {
                'repo:push' => 'push',
                'diagnostics:ping' => 'ping',
                default => $bitbucket,
            };
        }

        return 'push';
    }

    /**
     * The delivery's JSON, sent as the body or as a form's payload field.
     *
     * @return array<mixed>
     */
    private function payload(Request $request, string $body): array
    {
        $json = str_contains((string) $request->header('Content-Type', ''), 'application/x-www-form-urlencoded')
            ? (string) $request->input('payload', '')
            : $body;

        $decoded = json_decode($json, true);

        return is_array($decoded) ? $decoded : [];
    }

    /**
     * The branch a push went to, or null for a tag, a deleted branch or a
     * payload that names none.
     *
     * @param  array<mixed>  $payload
     */
    private function pushedBranch(array $payload): ?string
    {
        // GitHub, GitLab, Gitea, Forgejo, Gogs.
        if (is_string($payload['ref'] ?? null)) {
            if (($payload['deleted'] ?? false) === true || (is_string($payload['after'] ?? null) && preg_match('/^0+$/D', $payload['after']) === 1)) {
                return null;
            }

            return str_starts_with($payload['ref'], 'refs/heads/') ? substr($payload['ref'], 11) : null;
        }

        // Bitbucket: the last change that leaves a branch behind.
        $changes = $payload['push']['changes'] ?? null;

        if (is_array($changes)) {
            foreach (array_reverse($changes) as $change) {
                $new = is_array($change) ? ($change['new'] ?? null) : null;

                if (is_array($new) && ($new['type'] ?? null) === 'branch' && is_string($new['name'] ?? null)) {
                    return $new['name'];
                }
            }
        }

        return null;
    }

    private function reply(int $status, string $message): JsonResponse
    {
        return response()->json(['message' => $message], $status);
    }
}
