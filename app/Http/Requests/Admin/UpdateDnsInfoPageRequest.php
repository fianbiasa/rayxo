<?php

namespace App\Http\Requests\Admin;

use App\Services\DnsInfoPageService;
use Closure;
use Illuminate\Contracts\Validation\ValidationRule;
use Illuminate\Foundation\Http\FormRequest;
use Illuminate\Support\Str;

class UpdateDnsInfoPageRequest extends FormRequest
{
    /**
     * A website may be typed without https://.
     */
    protected function prepareForValidation(): void
    {
        $name = $this->input('name');
        $website = $this->input('website');

        $this->merge([
            'name' => is_string($name) ? Str::squish($name) : $name,
            'website' => is_string($website) && $website !== '' && ! str_contains($website, ':') ? 'https://'.$website : $website,
        ]);
    }

    /**
     * What the information page of a DNS server shows; both may be empty.
     *
     * @return array<string, ValidationRule|array<mixed>|string>
     */
    public function rules(): array
    {
        return [
            'name' => ['nullable', 'string', 'max:'.DnsInfoPageService::MAX_NAME, 'not_regex:/\p{C}/u'],
            'website' => [
                'nullable', 'string', 'max:'.DnsInfoPageService::MAX_WEBSITE, 'url:http,https',
                function (string $attribute, mixed $value, Closure $fail): void {
                    if (parse_url((string) $value, PHP_URL_USER) !== null) {
                        $fail(__('Enter the website without a username or password.'));
                    }
                },
            ],
        ];
    }

    /**
     * @return array<string, string>
     */
    public function messages(): array
    {
        return [
            'website.url' => __('Enter the full address of a website, such as https://example.com.'),
        ];
    }
}
