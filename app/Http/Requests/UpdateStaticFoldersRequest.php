<?php

namespace App\Http\Requests;

use App\Support\NginxRules;
use Illuminate\Contracts\Validation\ValidationRule;

class UpdateStaticFoldersRequest extends WebsiteSettingsRequest
{
    /**
     * Get the validation rules that apply to the request: every
     * folder of the website that Nginx sends from disk.
     *
     * @return array<string, ValidationRule|array<mixed>|string>
     */
    public function rules(): array
    {
        return NginxRules::staticFolderRules();
    }

    /**
     * The folders to store.
     *
     * @return list<array{path: string, folder: string, cache_seconds: int}>
     */
    public function staticFolders(): array
    {
        return array_map(fn (array $folder): array => [
            'path' => (string) $folder['path'],
            'folder' => (string) $folder['folder'],
            'cache_seconds' => (int) $folder['cache_seconds'],
        ], array_values((array) $this->validated('static_folders')));
    }

    /**
     * @return array<string, string>
     */
    public function messages(): array
    {
        return NginxRules::messages();
    }

    /**
     * Prepare the data for validation:
     * "static/" means /static, and "./dist/" the folder dist.
     */
    protected function prepareForValidation(): void
    {
        $rows = $this->input('static_folders');

        $this->merge(['static_folders' => is_array($rows) ? array_map(fn (mixed $row): mixed => is_array($row) ? [
            ...$row,
            'path' => NginxRules::path($row['path'] ?? null),
            'folder' => NginxRules::folder($row['folder'] ?? null),
        ] : $row, $rows) : []]);
    }
}
