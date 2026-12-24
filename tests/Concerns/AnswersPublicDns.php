<?php

namespace Tests\Concerns;

use GuzzleHttp\Promise\PromiseInterface;
use Illuminate\Http\Client\Factory;
use Illuminate\Http\Client\Request;
use Illuminate\Support\Facades\Http;

/**
 * Answers DNS over HTTPS as the internet would, without asking it.
 */
trait AnswersPublicDns
{
    /**
     * Let public DNS know the A records of $names only, instead of those of
     * an earlier call; null means that no resolver answers for the name.
     * $others are records of another type, as "NS example.com".
     *
     * @param  array<string, list<string>|null>  $names
     * @param  array<string, list<string>|null>  $others
     */
    protected function publicDns(array $names, array $others = []): void
    {
        $answer = function (Request $request) use ($names, $others): PromiseInterface {
            parse_str((string) parse_url($request->url(), PHP_URL_QUERY), $query);
            $name = (string) $query['name'];
            $type = (string) $query['type'];
            [$known, $key] = $type === 'A' ? [$names, $name] : [$others, "{$type} {$name}"];

            if (array_key_exists($key, $known) && $known[$key] === null) {
                return Http::response(['Status' => 2]);
            }

            return Http::response([
                'Status' => isset($known[$key]) ? 0 : 3,
                'Answer' => array_map(fn (string $data): array => [
                    'name' => $name, 'type' => ['A' => 1, 'NS' => 2, 'DS' => 43][$type] ?? 0, 'TTL' => 300, 'data' => $data,
                ], $known[$key] ?? []),
            ]);
        };

        Http::swap(new Factory);
        Http::fake(['cloudflare-dns.com/*' => $answer, 'dns.google/*' => $answer]);
    }
}
