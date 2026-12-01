<?php

namespace App\Enums;

enum AppInstallationStatus: string
{
    /** The agent is making the app. */
    case Installing = 'installing';

    case Active = 'active';

    /** The install did not finish; what it made was removed again. */
    case Failed = 'failed';

    /** The agent is removing the app's folder. */
    case Deleting = 'deleting';
}
