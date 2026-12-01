<?php

namespace App\Http\Requests;

use App\Support\WebSettings;
use Illuminate\Auth\Access\Response;
use Illuminate\Contracts\Validation\ValidationRule;
use Illuminate\Foundation\Http\FormRequest;
use Illuminate\Support\Facades\Gate;

/**
 * A staging copy of a WordPress site, and whether it opens only with a
 * login (a protected folder of its website). Only the account that owns
 * the site may make one, checked before the input is: other accounts'
 * sites are reported as missing.
 */
class CreateWordpressStagingRequest extends FormRequest
{
    public function authorize(): Response
    {
        return Gate::inspect('update', $this->route('wordpressSite'));
    }

    /**
     * Get the validation rules that apply to the request: the login of a
     * protected folder, as one made on the domain's page would be.
     *
     * @return array<string, ValidationRule|array<mixed>|string>
     */
    public function rules(): array
    {
        return [
            'protect' => ['required', 'boolean'],
            'username' => ['exclude_unless:protect,true', 'required', 'string', 'regex:'.WebSettings::LOGIN_PATTERN],
            'password' => ['exclude_unless:protect,true', 'required', 'string', 'min:12', 'max:128', 'regex:/^[^\p{Cc}]+$/u'],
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
            'password.regex' => __('Line breaks and control characters are not allowed.'),
        ];
    }

    /**
     * The login the copy opens with, if it is to ask for one.
     *
     * @return array{username: string, password: string}|null
     */
    public function login(): ?array
    {
        if (! $this->boolean('protect')) {
            return null;
        }

        return [
            'username' => $this->string('username')->toString(),
            'password' => $this->string('password')->toString(),
        ];
    }
}
