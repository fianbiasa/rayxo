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
     *
     * @param  array<string, list<string>|null>  $names
     */
    protected function publicDns(array $names): void
    {
        $answer = function (Request $request) use ($names): PromiseInterface {
            parse_str((string) parse_url($request->url(), PHP_URL_QUERY), $query);
            $name = (string) $query['name'];

            if (array_key_exists($name, $names) && $names[$name] === null) {
                return Http::response(['Status' => 2]);
            }

            return Http::response([
                'Status' => isset($names[$name]) ? 0 : 3,
                'Answer' => array_map(fn (string $address): array => ['name' => $name, 'type' => 1, 'TTL' => 300, 'data' => $address], $names[$name] ?? []),
            ]);
        };

        Http::swap(new Factory);
        Http::fake(['cloudflare-dns.com/*' => $answer, 'dns.google/*' => $answer]);
    }
}
