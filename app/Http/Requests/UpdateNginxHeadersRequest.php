<?php

namespace App\Http\Requests;

use App\Support\NginxRules;
use Illuminate\Contracts\Validation\ValidationRule;

class UpdateNginxHeadersRequest extends WebsiteSettingsRequest
{
    /**
     * Get the validation rules that apply to the request: every
     * response header the website sets, by path.
     *
     * @return array<string, ValidationRule|array<mixed>|string>
     */
    public function rules(): array
    {
        return NginxRules::headerRules();
    }

    /**
     * The headers to store.
     *
     * @return list<array{path: string, name: string, value: string}>
     */
    public function headers(): array
    {
        return array_map(fn (array $header): array => [
            'path' => (string) $header['path'],
            'name' => (string) $header['name'],
            'value' => (string) $header['value'],
        ], array_values((array) $this->validated('headers')));
    }

    /**
     * @return array<string, string>
     */
    public function messages(): array
    {
        return NginxRules::messages();
    }

    /**
     * Prepare the data for validation: "fonts/"
     * means /fonts, and nothing the whole website.
     */
    protected function prepareForValidation(): void
    {
        $rows = $this->input('headers');

        $this->merge(['headers' => is_array($rows) ? array_map(fn (mixed $row): mixed => is_array($row) ? [
            ...$row,
            'path' => NginxRules::path($row['path'] ?? ''),
            'name' => is_string($row['name'] ?? null) ? trim($row['name']) : null,
            'value' => is_string($row['value'] ?? null) ? trim($row['value']) : null,
        ] : $row, $rows) : []]);
    }
}
