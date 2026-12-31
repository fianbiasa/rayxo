<?php

/**
 * What the WHMCS module needs of WHMCS, and the panel in place of the
 * network: enough to run whmcs/modules/servers/rayxo/rayxo.php in a test.
 */

namespace WHMCS\Database {
    use Illuminate\Database\Query\Builder;
    use Illuminate\Support\Facades\DB;

    class Capsule
    {
        public static function table(string $table): Builder
        {
            return DB::table($table);
        }
    }
}

namespace WHMCS\Service {
    class Status
    {
        public const ACTIVE = 'Active';

        public const SUSPENDED = 'Suspended';
    }
}

namespace {
    define('WHMCS', true);

    class WhmcsStandIn
    {
        /**
         * Answers a request of the module, as rayxo_send() does.
         *
         * @var (Closure(string, string, list<string>, string|null): array{0: int, 1: string|false, 2: string})|null
         */
        public static ?Closure $send = null;

        /**
         * The module log, as WHMCS would store it.
         *
         * @var list<string>
         */
        public static array $log = [];
    }

    /**
     * @param  list<string>  $redact
     */
    function logModuleCall(string $module, string $action, mixed $request, mixed $response, mixed $data, array $redact): void
    {
        WhmcsStandIn::$log[] = str_replace($redact, '***', $action.' '.print_r($request, true).print_r($response, true).print_r($data, true));
    }

    /**
     * @param  list<string>  $headers
     * @return array{0: int, 1: string|false, 2: string}
     */
    function rayxo_send(string $method, string $url, array $headers, ?string $body): array
    {
        return (WhmcsStandIn::$send)($method, $url, $headers, $body);
    }
}
