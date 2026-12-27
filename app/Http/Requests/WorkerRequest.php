<?php

namespace App\Http\Requests;

use App\Enums\WorkerKind;
use App\Models\Worker;
use App\Rules\DocumentRoot;
use App\Services\WorkerService;
use App\Support\NginxRules;
use Closure;
use Illuminate\Auth\Access\Response;
use Illuminate\Contracts\Validation\ValidationRule;
use Illuminate\Foundation\Http\FormRequest;
use Illuminate\Support\Facades\Gate;
use Illuminate\Validation\Rule;

/**
 * Add a background process, or change one: the website it belongs to, the
 * folder it runs in, and its command (or for Reverb what its paths start
 * with). A process keeps its kind.
 */
class WorkerRequest extends FormRequest
{
    /**
     * The longest command in bytes, as the agent takes it.
     */
    public const MAX_COMMAND = 1024;

    public const MAX_PATH = 100;

    /**
     * Folder names of letters, digits and ._- that do not start with a dot.
     */
    public const PATH_PATTERN = '/^(?:\/[A-Za-z0-9_-][A-Za-z0-9._-]*)+$/D';

    /**
     * Only the account that owns the process; those of other accounts are
     * reported as missing.
     */
    public function authorize(): Response
    {
        $worker = $this->route('worker');

        if ($worker === null) {
            return Response::allow();
        }

        abort_unless($worker instanceof Worker, 404);

        return Gate::inspect('update', $worker);
    }

    /**
     * @return array<string, ValidationRule|array<mixed>|string>
     */
    public function rules(): array
    {
        return [
            ...self::workerRules(),
            'domain_id' => ['required', 'integer'],
        ];
    }

    /**
     * The rules of a process's own settings, which a restore checks too.
     *
     * @return array<string, array<mixed>>
     */
    public static function workerRules(): array
    {
        return [
            'name' => ['required', 'string', 'max:60', 'not_regex:/[\r\n\x00]/'],
            'kind' => ['required', 'string', Rule::enum(WorkerKind::class)],
            'command' => ['required_if:kind,'.WorkerKind::Command->value, 'nullable', 'string', 'not_regex:/[\r\n\x00]/', function (string $attribute, mixed $value, Closure $fail): void {
                if (is_string($value) && strlen($value) > self::MAX_COMMAND) {
                    $fail(__('The command may have at most :max characters.', ['max' => self::MAX_COMMAND]));
                }
            }],
            'folder' => ['required', 'string', 'max:'.DocumentRoot::MAX_LENGTH, new DocumentRoot],
            'path' => ['nullable', 'string', 'max:'.self::MAX_PATH, 'regex:'.self::PATH_PATTERN],
            'copies' => ['required', 'integer', 'between:1,'.WorkerService::MAX_COPIES],
        ];
    }

    /**
     * @return array<string, string>
     */
    public static function workerMessages(): array
    {
        return [
            'command.required_if' => __('Enter the command to keep running.'),
            'command.not_regex' => __('Write the command on one line.'),
            'path.regex' => __('Enter a path of the website like /reverb: names of letters, digits and ._- that do not start with a dot.'),
        ];
    }

    /**
     * @return array<string, string>
     */
    public function messages(): array
    {
        return self::workerMessages();
    }

    /**
     * @return array<string, string>
     */
    public function attributes(): array
    {
        return [
            'domain_id' => __('website'),
            'folder' => __('folder'),
            'copies' => __('number of copies'),
        ];
    }

    /**
     * What Reverb does not have is left out: it runs once, with a command
     * of its own. Only Reverb has a path.
     */
    protected function prepareForValidation(): void
    {
        $worker = $this->route('worker');
        $kind = $worker instanceof Worker ? $worker->kind->value : $this->input('kind');
        $isReverb = $kind === WorkerKind::Reverb->value;
        $command = $this->input('command');
        $path = NginxRules::path($this->input('path'));

        $this->merge([
            'name' => is_string($this->input('name')) ? trim($this->input('name')) : $this->input('name'),
            'kind' => $kind,
            'command' => $isReverb ? null : (is_string($command) ? trim($command) : $command),
            'folder' => DocumentRoot::normalize($this->input('folder')),
            'path' => $isReverb && $path !== '/' ? $path : null,
            'copies' => $isReverb ? 1 : $this->input('copies'),
        ]);
    }
}
