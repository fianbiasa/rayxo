<?php

namespace App\Support;

/**
 * The names of the server's services in the reader's language. The agent
 * names them in English, and keeps the name in the watchdog's events.
 */
class ServiceLabels
{
    /**
     * The name of a service; its own name in the agent's answer, or its
     * unit, for a service whose name is the same in every language.
     */
    public static function of(string $unit, ?string $label = null): string
    {
        return match ($unit) {
            'rayxo-srs.service' => __('SRS (forwarded email)'),
            'rayxo-queue.service' => __('Panel queue worker'),
            'rayxo-backup-queue.service' => __('Backup worker'),
            'rayxod.service' => __('RAYXO agent (rayxod)'),
            default => $label ?? $unit,
        };
    }

    /**
     * The agent's services or watchdog events with their names in the
     * reader's language.
     *
     * @param  array<array-key, mixed>  $rows
     * @return list<mixed>
     */
    public static function in(array $rows): array
    {
        return array_values(array_map(
            fn (mixed $row): mixed => is_array($row) && is_string($row['unit'] ?? null)
                ? ['label' => self::of($row['unit'], is_string($row['label'] ?? null) ? $row['label'] : null)] + $row
                : $row,
            $rows,
        ));
    }
}
