import type { TranslationKey } from '@/lib/i18n';
import { tk } from '@/lib/i18n';

const redis = tk(
    'Redis of the panel only listens on a socket inside the server, never on the network, and that of an account only for the account itself.',
);
const partitions = tk(
    'Partitions can only be chosen when a server is installed. The disk limits of the accounts and the alert about a disk that fills up cover this.',
);
const passwords = tk(
    'The panel sets the passwords of the accounts and has rules of its own for them. One that expires would lock an account out of SSH.',
);

/**
 * What Lynis advises that does not fit a server with RAYXO, by the name of
 * its test, and why. Lynis does not know what a server is for.
 */
export const auditNotes: Partial<Record<string, TranslationKey>> = {
    'AUTH-9282': passwords,
    'AUTH-9286': passwords,
    'DBS-1884': redis,
    'DBS-1886': redis,
    'DBS-1888': redis,
    'FILE-6310': partitions,
    'FIRE-4512': tk(
        'The firewall of RAYXO and the blocks of fail2ban and CrowdSec use nftables, which this test does not look at.',
    ),
    'HTTP-6640': tk(
        'Visitors reach the websites through Nginx, so this Apache module is of little use. fail2ban and CrowdSec block attackers.',
    ),
    'HTTP-6710': tk(
        'Every website and the panel accept TLS 1.2 and newer only. This is about a default of Nginx that none of them uses.',
    ),
    'HTTP-6712': tk(
        'The visits of every website are logged, in a file per domain that its owner can read in the panel.',
    ),
    'LOGG-2190': tk(
        'Databases and PHP keep temporary files open after deleting them. That is normal.',
    ),
    'PHP-2376': tk(
        'Many websites, WordPress plugins above all, need this setting, so it stays on.',
    ),
    'TOOL-5002': tk('RAYXO is the tool that manages this server.'),
};
