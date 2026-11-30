<?php

namespace App\Http\Requests;

use App\Models\WordpressSite;
use Illuminate\Auth\Access\Response;
use Illuminate\Contracts\Validation\ValidationRule;
use Illuminate\Foundation\Http\FormRequest;
use Illuminate\Support\Facades\Gate;
use Illuminate\Validation\Rule;

/**
 * A new password for one of a WordPress site's administrators. Only the
 * account that owns the site may set one, checked before the input is:
 * other accounts' sites are reported as missing.
 */
class ResetWordpressPasswordRequest extends FormRequest
{
    public function authorize(): Response
    {
        return Gate::inspect('update', $this->route('wordpressSite'));
    }

    /**
     * Get the validation rules that apply to the request: one of the site's
     * administrators, once the site was read, and the new password.
     *
     * @return array<string, ValidationRule|array<mixed>|string>
     */
    public function rules(): array
    {
        $site = $this->route('wordpressSite');
        $logins = $site instanceof WordpressSite ? array_column($site->admins ?? [], 'login') : [];

        return [
            'login' => [
                'required',
                'string',
                'regex:/^[A-Za-z0-9_.@][A-Za-z0-9 _.@-]{0,59}$/D',
                ...($logins === [] ? [] : [Rule::in($logins)]),
            ],
            'password' => ['required', 'string', 'min:12', 'max:128', 'regex:/^[^\p{Cc}]+$/u'],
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
            'login.in' => __('Choose one of the site\'s administrators.'),
            'login.regex' => __('This is not a WordPress username.'),
            'password.regex' => __('Line breaks and control characters are not allowed.'),
        ];
    }
}
