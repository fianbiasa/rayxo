<?php

namespace Tests\Unit;

use App\Support\DnsJoinCode;
use PHPUnit\Framework\Attributes\DataProvider;
use PHPUnit\Framework\TestCase;

class DnsJoinCodeTest extends TestCase
{
    private function code(string $server = 'web1.example.net', string $address = '192.0.2.10'): DnsJoinCode
    {
        return new DnsJoinCode($server, 'ns1.example.org', $address, 'rayxo-0011223344556677', base64_encode(str_repeat('k', 32)));
    }

    public function test_a_code_reads_back_as_what_it_was_made_of()
    {
        $this->assertEquals($this->code(), DnsJoinCode::decode($this->code()->encode()));
    }

    public function test_spaces_and_line_breaks_from_copying_do_not_matter()
    {
        $this->assertEquals($this->code(), DnsJoinCode::decode("\n  ".wordwrap($this->code()->encode(), 60, "\r\n ", true)." \n"));
    }

    public function test_a_code_without_its_end_is_not_read()
    {
        $code = $this->code()->encode();

        foreach (range(1, strlen($code) - 1) as $missing) {
            $this->assertNull(DnsJoinCode::decode(substr($code, 0, -$missing)));
        }
    }

    /**
     * @return array<string, array{string}>
     */
    public static function strangeCodes(): array
    {
        $sign = fn (array $data): string => 'rayxo-dns-'.($content = rtrim(strtr(base64_encode((string) json_encode($data)), '+/', '-_'), '=')).'.'.substr(hash('sha256', $content), 0, 8);
        $good = ['v' => 1, 'server' => 'web1.example.net', 'node' => 'ns1.example.org', 'address' => '192.0.2.10', 'key' => 'rayxo-1', 'secret' => base64_encode(str_repeat('k', 32))];

        return [
            'nothing' => [''],
            'other text' => ['hello'],
            'another version' => [$sign(['v' => 2] + $good)],
            'no address' => [$sign(array_diff_key($good, ['address' => 1]))],
            'a list as a name' => [$sign(['node' => ['ns1.example.org']] + $good)],
            'not a host name' => [$sign(['node' => "ns1.example.org\nevil"] + $good)],
            'not an address' => [$sign(['address' => 'ns1.example.org'] + $good)],
            'a key name with a path' => [$sign(['key' => '../key'] + $good)],
            'a short secret' => [$sign(['secret' => base64_encode('short')] + $good)],
        ];
    }

    #[DataProvider('strangeCodes')]
    public function test_a_strange_code_is_not_read(string $code)
    {
        $this->assertNull(DnsJoinCode::decode($code));
    }

    public function test_every_key_is_its_own()
    {
        $this->assertNotSame(DnsJoinCode::newKeyName(), DnsJoinCode::newKeyName());
        $this->assertSame(32, strlen((string) base64_decode(DnsJoinCode::newSecret(), true)));
        $this->assertMatchesRegularExpression('/^rayxo-[0-9a-f]{16}$/D', DnsJoinCode::newKeyName());
    }
}
