<?php

namespace App\Http\Requests;

use App\Enums\AppRecipe;
use App\Services\AppService;
use Illuminate\Contracts\Validation\ValidationRule;
use Illuminate\Foundation\Http\FormRequest;
use Illuminate\Validation\Rule;

/**
 * A new app for one of the account's domains: its recipe, the folder it
 * gets in the domain's folder, the PHP version it runs on, and whether it
 * gets a MySQL database of its own. The domain and the PHP version are
 * checked by AppService.
 */
class StoreAppRequest extends FormRequest
{
    /**
     * Get the validation rules that apply to the request.
     *
     * @return array<string, ValidationRule|array<mixed>|string>
     */
    public function rules(): array
    {
        return [
            'domain_id' => ['required', 'integer'],
            'recipe' => ['required', Rule::enum(AppRecipe::class)],
            'folder' => ['required', 'string', 'regex:'.AppService::FOLDER_PATTERN, Rule::notIn(AppService::RESERVED_FOLDERS)],
            'php_version' => ['required', 'string', 'regex:/^[0-9]+\.[0-9]+$/D'],
            'database' => ['required', 'boolean'],
        ];
    }

    /**
     * Get custom messages for validator errors.
     *
     * @return array<string, string>
     */
    public function messages(): array
    {
        return [
            'folder.regex' => __('Use lowercase letters, digits, dots, dashes and underscores, starting with a letter or digit.'),
            'folder.not_in' => __('This folder name is taken by the website itself; choose another.'),
        ];
    }

    /**
     * The app as the service takes it.
     *
     * @return array{recipe: string, folder: string, php_version: string, database: bool}
     */
    public function app(): array
    {
        return [
            'recipe' => $this->string('recipe')->toString(),
            'folder' => $this->string('folder')->toString(),
            'php_version' => $this->string('php_version')->toString(),
            'database' => $this->boolean('database'),
        ];
    }
}
