<?php

namespace App\Http\Requests;

use App\Concerns\AppEnvironmentInput;
use App\Enums\PythonAppType;
use Illuminate\Contracts\Validation\ValidationRule;
use Illuminate\Validation\Rule;

/**
 * Turn a domain's Python app on, or change its type, app object and
 * environment. The agent validates these again before it writes anything;
 * this keeps obvious mistakes out of the UI.
 */
class PythonAppRequest extends WebsiteSettingsRequest
{
    use AppEnvironmentInput;

    /**
     * The most environment variables one app may set.
     */
    public const int MAX_ENV = 100;

    /**
     * The variables RAYXO sets in the app's environment itself: the
     * virtualenv, the PATH into it and the socket the app listens on. The
     * agent refuses them too.
     *
     * @var list<string>
     */
    public const array RESERVED_ENV = ['VIRTUAL_ENV', 'PATH', 'RAYXO_PYTHON_SOCKET'];

    /**
     * Get the validation rules that apply to the request.
     *
     * @return array<string, ValidationRule|array<mixed>|string>
     */
    public function rules(): array
    {
        return self::appRules();
    }

    /**
     * @return array<string, string>
     */
    public function messages(): array
    {
        return self::appMessages();
    }

    /**
     * The rules of an app's type, app object and environment (name/value
     * pairs), also for the apps a backup brings back.
     *
     * @return array<string, array<mixed>>
     */
    public static function appRules(): array
    {
        return [
            'type' => ['required', Rule::enum(PythonAppType::class)],
            // gunicorn's module:object, both dotted Python names, the object
            // optionally an app factory called with no arguments
            // (main:create_app()); a single token, so it is one argument to
            // gunicorn (the agent's ValidModule enforces the same).
            'module' => ['required', 'string', 'max:255', 'regex:/^[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_]*)*:[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_]*)*(\(\))?$/'],
            'env' => ['present', 'array', 'max:'.self::MAX_ENV],
            'env.*' => ['array:name,value'],
            'env.*.name' => ['required', 'string', 'distinct', 'regex:/^[A-Za-z_][A-Za-z0-9_]*$/', Rule::notIn(self::RESERVED_ENV)],
            'env.*.value' => ['present', 'string', 'max:4096', 'regex:/^[^\r\n]*$/'],
        ];
    }

    /**
     * @return array<string, string>
     */
    public static function appMessages(): array
    {
        return [
            'module.regex' => __('The app is module:object, like app:app or mysite.wsgi:application.'),
            'env.*.name.regex' => __('A variable name has letters, digits and underscores, and does not start with a digit.'),
            'env.*.name.distinct' => __('Each variable can be set once.'),
            'env.*.name.not_in' => __('RAYXO sets this variable itself.'),
            'env.*.value.regex' => __('A variable value is a single line.'),
        ];
    }

    /**
     * The app's type.
     */
    public function type(): PythonAppType
    {
        return PythonAppType::from((string) $this->validated('type'));
    }

    /**
     * The app object, trimmed.
     */
    public function module(): string
    {
        return trim((string) $this->validated('module'));
    }

    /**
     * The environment as a name => value map.
     *
     * @return array<string, string>
     */
    public function env(): array
    {
        $env = [];

        /** @var array<int, array{name: string, value: string}> $pairs */
        $pairs = (array) $this->validated('env');

        foreach ($pairs as $pair) {
            $env[$pair['name']] = $pair['value'];
        }

        return $env;
    }

    protected function prepareForValidation(): void
    {
        $this->merge([
            'module' => is_string($this->input('module')) ? trim($this->input('module')) : $this->input('module'),
            'env' => $this->envInput(),
        ]);
    }
}
