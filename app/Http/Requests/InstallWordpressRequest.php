<?php

namespace App\Http\Requests;

use App\Models\WordpressSite;
use App\Services\WordpressService;
use Closure;
use Illuminate\Contracts\Validation\ValidationRule;
use Illuminate\Foundation\Http\FormRequest;
use Illuminate\Validation\Rule;

class InstallWordpressRequest extends FormRequest
{
    /**
     * Admin usernames attackers try first; a new site may not use them.
     *
     * @var list<string>
     */
    public const GUESSABLE_ADMINS = ['admin', 'administrator', 'root', 'wordpress', 'webmaster', 'test', 'user'];

    /**
     * Get the validation rules that apply to the request: one of the
     * account's domains, the folder inside its website, and the new site's
     * title, admin and language.
     *
     * @return array<string, ValidationRule|array<mixed>|string>
     */
    public function rules(): array
    {
        return [
            'domain_id' => ['required', 'integer', Rule::exists('domains', 'id')->where('user_id', $this->user()?->id)],
            'path' => [
                'nullable',
                'string',
                'max:201',
                'regex:'.WordpressService::PATH_PATTERN,
                function (string $attribute, mixed $value, Closure $fail): void {
                    foreach (explode('/', (string) $value) as $name) {
                        if (in_array(strtolower($name), WordpressSite::RESERVED_FOLDERS, true)) {
                            $fail(__('This folder name belongs to WordPress itself; choose another.'));
                        }
                    }
                },
            ],
            'title' => ['required', 'string', 'max:100', 'regex:/^[^\p{Cc}]+$/u'],
            'admin_user' => [
                'required',
                'string',
                'regex:/^[A-Za-z0-9][A-Za-z0-9._@-]{2,59}$/D',
                function (string $attribute, mixed $value, Closure $fail): void {
                    if (in_array(strtolower((string) $value), self::GUESSABLE_ADMINS, true)) {
                        $fail(__('This username is the first one attackers try; choose another.'));
                    }
                },
            ],
            'admin_email' => ['required', 'string', 'max:100', 'email', 'regex:/^[^\s@"\'<>]+@[^\s@"\'<>]+\.[^\s@"\'<>]+$/D'],
            'password' => ['required', 'string', 'min:12', 'max:128', 'regex:/^[^\p{Cc}]+$/u'],
            'language' => ['required', Rule::in(array_keys(WordpressService::LOCALES))],
        ];
    }

    /**
     * The new site the request asks for.
     *
     * @return array{path: string, title: string, admin_user: string, admin_email: string, admin_password: string, language: string}
     */
    public function site(): array
    {
        return [
            'path' => $this->string('path')->toString(),
            'title' => $this->string('title')->toString(),
            'admin_user' => $this->string('admin_user')->toString(),
            'admin_email' => $this->string('admin_email')->toString(),
            'admin_password' => $this->string('password')->toString(),
            'language' => $this->string('language')->toString(),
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
            'path.regex' => __('Use at most two folder names of letters, digits, dots, dashes and underscores.'),
            'title.regex' => __('Line breaks and control characters are not allowed.'),
            'admin_user.regex' => __('Use 3 to 60 letters, digits, dots, dashes, underscores or @.'),
            'admin_email.regex' => __('Enter a valid email address.'),
            'password.regex' => __('Line breaks and control characters are not allowed.'),
        ];
    }

    /**
     * Prepare the data for validation.
     */
    protected function prepareForValidation(): void
    {
        $this->merge([
            'path' => trim((string) $this->input('path'), ' /'),
            'title' => trim((string) $this->input('title')),
            'admin_user' => trim((string) $this->input('admin_user')),
            'admin_email' => trim((string) $this->input('admin_email')),
        ]);
    }
}
