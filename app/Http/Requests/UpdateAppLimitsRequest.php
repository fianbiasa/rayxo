<?php

namespace App\Http\Requests;

use App\Support\NginxRules;
use Illuminate\Contracts\Validation\ValidationRule;

class UpdateAppLimitsRequest extends WebsiteSettingsRequest
{
    /**
     * Get the validation rules that apply to the request: how
     * much and how long the website's app may take.
     *
     * @return array<string, ValidationRule|array<mixed>|string>
     */
    public function rules(): array
    {
        return NginxRules::appRules();
    }

    /**
     * The limits to store; null is the default.
     *
     * @return array{max_body_mb: int|null, timeout: int|null, streaming: bool}
     */
    public function limits(): array
    {
        $size = $this->validated('max_body_mb');
        $timeout = $this->validated('timeout');

        return [
            'max_body_mb' => $size === null ? null : (int) $size,
            'timeout' => $timeout === null ? null : (int) $timeout,
            'streaming' => $this->boolean('streaming'),
        ];
    }

    /**
     * @return array<string, string>
     */
    public function messages(): array
    {
        return NginxRules::messages();
    }
}
