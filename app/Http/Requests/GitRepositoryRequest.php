<?php

namespace App\Http\Requests;

use App\Models\GitRepository;
use App\Rules\DocumentRoot;
use App\Rules\GitBranch;
use App\Rules\GitRepositoryUrl;
use Illuminate\Auth\Access\Response;
use Illuminate\Contracts\Validation\ValidationRule;
use Illuminate\Foundation\Http\FormRequest;
use Illuminate\Support\Facades\Gate;

/**
 * Add a Git repository, or change one: where it is (HTTPS or SSH), the
 * branch to deploy, the folder inside domains/ it deploys to, an optional
 * post-deploy command and the domain whose app restarts after a deploy.
 */
class GitRepositoryRequest extends FormRequest
{
    /**
     * The longest post-deploy command, as the agent takes it.
     */
    public const MAX_COMMAND = 4000;

    public function authorize(): Response
    {
        $repository = $this->route('gitRepository');

        if ($repository === null) {
            return Response::allow();
        }

        abort_unless($repository instanceof GitRepository, 404);

        return Gate::inspect('update', $repository);
    }

    /**
     * @return array<string, ValidationRule|array<mixed>|string>
     */
    public function rules(): array
    {
        return [
            ...self::repositoryRules(),
            'domain_id' => ['nullable', 'integer'],
        ];
    }

    /**
     * The rules of a repository's own settings, which a restore checks too.
     *
     * @return array<string, array<mixed>>
     */
    public static function repositoryRules(): array
    {
        return [
            'url' => ['required', 'string', 'max:'.GitRepositoryUrl::MAX_LENGTH, new GitRepositoryUrl],
            'branch' => ['required', 'string', 'max:'.GitBranch::MAX_LENGTH, new GitBranch],
            'folder' => ['required', 'string', 'max:'.DocumentRoot::MAX_LENGTH, new DocumentRoot],
            'post_deploy_command' => ['nullable', 'string', 'max:'.self::MAX_COMMAND, 'not_regex:/\x00/'],
        ];
    }

    /**
     * @return array<string, string>
     */
    public function attributes(): array
    {
        return [
            'url' => __('repository address'),
            'folder' => __('folder'),
            'post_deploy_command' => __('post-deploy command'),
        ];
    }

    protected function prepareForValidation(): void
    {
        $command = $this->input('post_deploy_command');
        $command = is_string($command) ? trim(str_replace("\r\n", "\n", $command)) : $command;

        $this->merge([
            'url' => is_string($this->input('url')) ? trim($this->input('url')) : $this->input('url'),
            'branch' => is_string($this->input('branch')) ? trim($this->input('branch')) : $this->input('branch'),
            'folder' => DocumentRoot::normalize($this->input('folder')),
            'post_deploy_command' => $command === '' ? null : $command,
            'domain_id' => $this->input('domain_id') === '' ? null : $this->input('domain_id'),
        ]);
    }
}
