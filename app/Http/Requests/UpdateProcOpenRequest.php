<?php

namespace App\Http\Requests;

use Illuminate\Contracts\Validation\ValidationRule;

class UpdateProcOpenRequest extends WebsiteSettingsRequest
{
    /**
     * Get the validation rules that apply to the request: whether the
     * website's PHP may start programs with proc_open.
     *
     * @return array<string, ValidationRule|array<mixed>|string>
     */
    public function rules(): array
    {
        return [
            'proc_open_enabled' => ['required', 'boolean'],
        ];
    }
}
