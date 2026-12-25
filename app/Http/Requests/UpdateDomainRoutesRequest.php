<?php

namespace App\Http\Requests;

use App\Support\NginxRules;
use Illuminate\Contracts\Validation\ValidationRule;

class UpdateDomainRoutesRequest extends WebsiteSettingsRequest
{
    /**
     * Get the validation rules that apply to the request: every
     * path of the website that another website of the account answers.
     *
     * @return array<string, ValidationRule|array<mixed>|string>
     */
    public function rules(): array
    {
        return NginxRules::routeRules($this->website());
    }

    /**
     * The paths to store.
     *
     * @return list<array{path: string, target_id: int}>
     */
    public function routes(): array
    {
        return array_map(fn (array $route): array => [
            'path' => (string) $route['path'],
            'target_id' => (int) $route['target_id'],
        ], array_values((array) $this->validated('routes')));
    }

    /**
     * @return array<string, string>
     */
    public function messages(): array
    {
        return NginxRules::messages();
    }

    /**
     * Prepare the data for validation: "api/"
     * means /api.
     */
    protected function prepareForValidation(): void
    {
        $rows = $this->input('routes');

        $this->merge(['routes' => is_array($rows) ? array_map(fn (mixed $row): mixed => is_array($row) ? [
            ...$row,
            'path' => NginxRules::path($row['path'] ?? null),
        ] : $row, $rows) : []]);
    }
}
