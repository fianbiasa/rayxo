<?php

namespace App\Enums;

enum WorkerKind: string
{
    /** A command of the account's own, such as a queue worker. */
    case Command = 'command';

    /** Laravel Reverb: a WebSocket server its website sends visitors to. */
    case Reverb = 'reverb';
}
