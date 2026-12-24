<?php

namespace App\Enums;

/**
 * Where a zone stands with DNSSEC, as the internet sees it. The registrar
 * publishes a digest of the zone's key (the DS record): from then on,
 * resolvers that check DNSSEC refuse every answer that is not signed with it.
 */
enum DnssecState: string
{
    /** Not signed, and no resolver expects it to be. */
    case Off = 'off';

    /**
     * Not signed here, while the registrar has a DS record: resolvers that
     * check DNSSEC refuse the domain.
     */
    case Stray = 'stray';

    /** Not every nameserver of the domain answers with signatures yet. */
    case Signing = 'signing';

    /**
     * Every nameserver signs, but resolvers may still have answers from
     * before, which they would refuse with a DS record.
     */
    case Settling = 'settling';

    /** Every nameserver signs; the DS record can go to the registrar. */
    case Ready = 'ready';

    /** The registrar has the DS record of this key: the domain is protected. */
    case Active = 'active';

    /** The registrar has the DS record of another key only. */
    case Mismatch = 'mismatch';

    /** The registrar has the DS record, but a nameserver does not sign. */
    case Broken = 'broken';

    /** The domain's nameservers are not those of this server. */
    case Elsewhere = 'elsewhere';

    /** The domain has no nameservers on the internet (yet). */
    case Unregistered = 'unregistered';

    /** Public DNS or the nameservers could not be asked. */
    case Unknown = 'unknown';

    /**
     * Whether resolvers that check DNSSEC refuse the domain now.
     */
    public function isBroken(): bool
    {
        return in_array($this, [self::Stray, self::Mismatch, self::Broken], true);
    }
}
