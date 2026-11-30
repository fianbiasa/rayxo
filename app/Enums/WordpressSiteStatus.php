<?php

namespace App\Enums;

enum WordpressSiteStatus: string
{
    /** The agent is downloading and setting up WordPress. */
    case Installing = 'installing';

    case Active = 'active';

    /** The install did not finish; what it put there was removed again. */
    case Failed = 'failed';

    /** The agent is removing the site's files. */
    case Deleting = 'deleting';
}
