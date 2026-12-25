<?php

namespace App\Agent;

/**
 * The agent has the request, but its answer never came: it may have done what
 * was asked, or be busy with it still.
 */
class NoAnswerException extends AgentException {}
