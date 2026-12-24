<?php

namespace Tests\Unit;

use App\Support\DnssecKey;
use PHPUnit\Framework\Attributes\DataProvider;
use PHPUnit\Framework\TestCase;

class DnssecKeyTest extends TestCase
{
    /** What PowerDNS 4.8 gives for this key in the zone example.com. */
    private const PRIVATE = 'AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQE=';

    private const PUBLIC = 'b/A7lJJBzh2t1DUZ5pYOCoW0GmmgXDKBA6orzhWUyhY8T3U6Vb8B3FP2wLDH7ueLQMb/fSWpbiKCuYnO9xwUSg==';

    private const DS = [
        '8933 13 1 d0450ace35b34fb4459acc8745a4797d2864a1a8',
        '8933 13 2 acbfb71bdd7684ef4481743eb3907bc50156e509a2f9a38b00c45dc46f44b3a6',
        '8933 13 4 8b084f01a04c98136a5483caa8388594fe8a25bd40e056bef0effa856ed4aaf7bf848c6b5d86ceab34a0612ccc7c087b',
    ];

    public function test_the_ds_record_is_the_one_powerdns_makes_of_the_same_key()
    {
        $key = DnssecKey::fromPrivate(self::PRIVATE);

        $this->assertSame(self::PUBLIC, $key->public());
        $this->assertSame(8933, $key->tag());
        $this->assertSame(strtoupper(explode(' ', self::DS[1])[3]), $key->digest('example.com'));

        foreach (self::DS as $ds) {
            $this->assertTrue($key->matches('example.com', $ds));
            $this->assertTrue($key->matches('example.com', strtoupper($ds)));
            $this->assertFalse($key->matches('example.org', $ds));
            $this->assertFalse(DnssecKey::generate()->matches('example.com', $ds));
        }

        foreach (['', 'nonsense', '8933 13 2', '8933 8 2 '.explode(' ', self::DS[1])[3], '8933 13 3 '.explode(' ', self::DS[1])[3], '1 13 2 '.explode(' ', self::DS[1])[3]] as $other) {
            $this->assertFalse($key->matches('example.com', $other));
        }
    }

    public function test_a_new_key_is_the_same_after_it_was_kept()
    {
        // Enough for numbers with leading zeros, which OpenSSL leaves out.
        for ($i = 0; $i < 600; $i++) {
            $key = DnssecKey::generate();
            $kept = DnssecKey::fromPrivate($key->private());

            $this->assertSame(32, strlen((string) base64_decode($key->private(), true)));
            $this->assertSame(64, strlen((string) base64_decode($key->public(), true)));
            $this->assertSame($key->public(), $kept?->public());
        }
    }

    #[DataProvider('notKeys')]
    public function test_only_a_number_of_the_curve_is_a_key(string $value)
    {
        $this->assertNull(DnssecKey::fromPrivate($value));
    }

    /**
     * @return array<string, array{string}>
     */
    public static function notKeys(): array
    {
        return [
            'nothing' => [''],
            'text' => ['not a key'],
            'too short' => [base64_encode(str_repeat("\1", 31))],
            'too long' => [base64_encode(str_repeat("\1", 33))],
            'zero' => [base64_encode(str_repeat("\0", 32))],
            'beyond the curve' => [base64_encode(str_repeat("\xff", 32))],
            'the order of the curve' => [base64_encode((string) hex2bin('ffffffff00000000ffffffffffffffffbce6faada7179e84f3b9cac2fc632551'))],
            'with a line after it' => [self::PRIVATE."\n"],
        ];
    }
}
