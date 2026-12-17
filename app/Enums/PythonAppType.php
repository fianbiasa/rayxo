<?php

namespace App\Enums;

enum PythonAppType: string
{
    // A WSGI app (Flask, Django and the like), in gunicorn's own workers.
    case Wsgi = 'wsgi';
    // An ASGI app (FastAPI, Starlette and the like), in uvicorn's worker.
    case Asgi = 'asgi';
}
