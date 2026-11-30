<?php

namespace App\Http\Requests;

use App\Models\WordpressSite;
use Illuminate\Auth\Access\Response;
use Illuminate\Contracts\Validation\ValidationRule;
use Illuminate\Foundation\Http\FormRequest;
use Illuminate\Support\Facades\Gate;
use Illuminate\Validation\Rule;
use Illuminate\Validation\Validator;

/**
 * An update of a WordPress site. Only the account that owns it may ask for
 * one, checked before the input is: other accounts' sites are reported as
 * missing, never through what their plugins are called.
 */
class UpdateWordpressRequest extends FormRequest
{
    public function authorize(): Response
    {
        return Gate::inspect('update', $this->route('wordpressSite'));
    }

    /**
     * Get the validation rules that apply to the request: the core, and all
     * or some of the site's plugins and themes, by the names WordPress gives
     * them.
     *
     * @return array<string, ValidationRule|array<mixed>|string>
     */
    public function rules(): array
    {
        $site = $this->route('wordpressSite');
        $known = fn (?array $items): array => array_column($items ?? [], 'name');

        return [
            'core' => ['boolean'],
            'all_plugins' => ['boolean'],
            'plugins' => ['array', 'max:200'],
            'plugins.*' => ['string', 'regex:/^[a-z0-9][a-z0-9._-]{0,99}$/D', ...$this->within($site instanceof WordpressSite ? $known($site->plugins) : [])],
            'all_themes' => ['boolean'],
            'themes' => ['array', 'max:200'],
            'themes.*' => ['string', 'regex:/^[a-z0-9][a-z0-9._-]{0,99}$/D', ...$this->within($site instanceof WordpressSite ? $known($site->themes) : [])],
        ];
    }

    /**
     * Get the "after" validation callables for the request.
     *
     * @return array<int, callable>
     */
    public function after(): array
    {
        return [
            function (Validator $validator): void {
                if (! $this->boolean('core') && ! $this->boolean('all_plugins') && ! $this->boolean('all_themes')
                    && $this->array('plugins') === [] && $this->array('themes') === []) {
                    $validator->errors()->add('core', __('Choose what to update.'));
                }
            },
        ];
    }

    /**
     * The update the request asks for.
     *
     * @return array{core: bool, all_plugins: bool, plugins: list<string>, all_themes: bool, themes: list<string>}
     */
    public function what(): array
    {
        return [
            'core' => $this->boolean('core'),
            'all_plugins' => $this->boolean('all_plugins'),
            'plugins' => array_values(array_map('strval', $this->array('plugins'))),
            'all_themes' => $this->boolean('all_themes'),
            'themes' => array_values(array_map('strval', $this->array('themes'))),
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
            'plugins.*.in' => __('This plugin is not part of the site.'),
            'themes.*.in' => __('This theme is not part of the site.'),
        ];
    }

    /**
     * A rule keeping names to those the site is known to have, once it was
     * read.
     *
     * @param  list<string>  $names
     * @return list<mixed>
     */
    private function within(array $names): array
    {
        return $names === [] ? [] : [Rule::in($names)];
    }
}
