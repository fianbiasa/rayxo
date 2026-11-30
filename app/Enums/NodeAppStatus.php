<?php

namespace App\Enums;

enum NodeAppStatus: string
{
    case Pending = 'pending';
    case Active = 'active';
    case Failed = 'failed';
    // Brought back by a restore and still off: it is turned on once the
    // restore has put its files back.
    case Restoring = 'restoring';
}
