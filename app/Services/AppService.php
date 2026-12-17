<?php

namespace App\Services;

use App\Enums\AccountStatus;
use App\Enums\AppInstallationStatus;
use App\Enums\AppRecipe;
use App\Enums\DomainStatus;
use App\Enums\DomainType;
use App\Enums\Role;
use App\Listeners\ApplyAppTaskResult;
use App\Models\AppInstallation;
use App\Models\Domain;
use App\Models\User;
use Illuminate\Support\Arr;
use Illuminate\Support\Collection;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Str;
use Illuminate\Validation\ValidationException;

/**
 * Installs apps from recipes (Laravel) in a folder of an account's domain,
 * domains/<domain>/<folder>, beside the domain's website folder. The agent
 * makes the app with Composer as the account, on the PHP version chosen
 * for it; once it is made, the domain is served from the app's public
 * folder, whose .htaccess sends every request to index.php, so the
 * website's configuration needs nothing else ({@see ApplyAppTaskResult}).
 */
class AppService
{
    /** A folder an app can get inside its domain's folder. */
    public const FOLDER_PATTERN = '/^[a-z0-9][a-z0-9._-]{0,63}$/D';

    /**
     * Folder names an app may not take: the website folder RAYXO makes, and
     * those its web servers serve or log to.
     *
     * @var list<string>
     */
    public const RESERVED_FOLDERS = ['public_html', 'cgi-bin', 'logs'];

    public function __construct(
        private TaskDispatcher $tasks,
        private AuditLogger $audit,
        private DatabaseService $databases,
        private DomainService $domains,
        private PhpVersionService $phpVersions,
    ) {}

    /**
     * Install an app in a new folder of the domain, on a PHP version it runs
     * on, with a MySQL database of its own when asked (within the package's
     * database limit). The domain runs on that PHP version from now on, and
     * is served from the app once the agent has made it.
     *
     * @param  array{recipe: string, folder: string, php_version: string, database: bool}  $input
     *
     * @throws ValidationException
     */
    public function install(User $account, Domain $domain, array $input, User $actor): AppInstallation
    {
        $this->ensureAccountIsActive($account, 'domain_id');
        $this->ensureDomainCanServeAnApp($account, $domain);

        $recipe = AppRecipe::from($input['recipe']);
        $phpVersion = $input['php_version'];

        if (! in_array($phpVersion, $this->phpVersions->available(), true) || version_compare($phpVersion, $recipe->minimumPhp(), '<')) {
            throw ValidationException::withMessages([
                'php_version' => __(':app needs PHP :version or newer.', ['app' => $recipe->label(), 'version' => $recipe->minimumPhp()]),
            ]);
        }

        $name = $input['database'] ? $this->databases->freeName($account, 'app') : null;
        $databasePassword = Str::random(32);

        return DB::transaction(function () use ($account, $domain, $input, $actor, $recipe, $phpVersion, $name, $databasePassword): AppInstallation {
            $database = null;
            $databaseUser = null;

            if ($name !== null) {
                try {
                    $database = $this->databases->createDatabase($account, $name, $actor, ['name' => $name, 'password' => $databasePassword]);
                } catch (ValidationException $exception) {
                    throw ValidationException::withMessages(['database' => Arr::flatten($exception->errors())]);
                }

                $databaseUser = $account->databaseUsers()->where('name', $database->name)->firstOrFail();
            }

            // The website runs on the app's PHP version before the app is
            // made, as the agent applies the domain first.
            if ($domain->php_version !== $phpVersion) {
                $this->domains->changePhpVersion($domain, $phpVersion, $actor);
            }

            $app = new AppInstallation;
            $app->forceFill([
                'user_id' => $account->id,
                'domain_id' => $domain->id,
                'recipe' => $recipe,
                'folder' => $input['folder'],
                'php_version' => $phpVersion,
                'database_id' => $database?->id,
                'database_user_id' => $databaseUser?->id,
                'status' => AppInstallationStatus::Installing,
            ])->save();
            $app->setRelation('domain', $domain);

            $task = $this->tasks->dispatch('app.install', [
                'username' => $account->username,
                'folder' => $app->path(),
                'recipe' => $recipe->value,
                'php_version' => $phpVersion,
                'url' => $app->url(),
                'database' => $database->name ?? '',
                'database_user' => $databaseUser->name ?? '',
                'database_password' => $database === null ? '' : $databasePassword,
            ], $account, $actor);

            $app->forceFill(['task_id' => $task->id])->save();

            $this->audit->record('app.installed', $app, [
                'app' => $recipe->label(),
                'domain' => $domain->name,
                'folder' => $app->path(),
                'database' => $database?->name,
            ], $actor);

            return $app;
        });
    }

    /**
     * Serve the domain from the app the agent made, from its public folder.
     * The domain's former folder is kept, to go back to when the app goes.
     *
     * @throws ValidationException
     */
    public function serve(AppInstallation $app, User $actor): void
    {
        $domain = $app->domain;

        DB::transaction(function () use ($app, $domain, $actor): void {
            $app->forceFill(['previous_root' => $domain->document_root])->save();

            $this->domains->setDocumentRoot($domain, $app->publicPath(), $actor);
        });
    }

    /**
     * Remove the app: its domain goes back to the folder it was served from
     * before, then the agent removes the app's folder with all it holds,
     * and, when asked, its database and database user. The record goes once
     * the agent reports success.
     *
     * @throws ValidationException
     */
    public function delete(AppInstallation $app, bool $withDatabase, User $actor): void
    {
        if ($app->isBusy() || ! in_array($app->status, [AppInstallationStatus::Active, AppInstallationStatus::Failed], true)) {
            throw ValidationException::withMessages([
                'app' => __('Wait until the current task on this app has finished.'),
            ]);
        }

        $account = $app->account;
        $this->ensureAccountIsActive($account, 'app');

        DB::transaction(function () use ($app, $account, $withDatabase, $actor): void {
            $domain = $app->domain;

            if ($domain->document_root === $app->publicPath()) {
                try {
                    $this->domains->setDocumentRoot($domain, $app->previous_root, $actor);
                } catch (ValidationException $exception) {
                    throw ValidationException::withMessages(['app' => Arr::flatten($exception->errors())]);
                }
            }

            $app->forceFill(['status' => AppInstallationStatus::Deleting])->save();

            $task = $this->tasks->dispatch('app.delete', [
                'username' => $account->username,
                'folder' => $app->path(),
            ], $account, $actor);

            $app->forceFill(['task_id' => $task->id])->save();

            $database = $withDatabase ? $app->database : null;
            $databaseUser = $withDatabase ? $app->databaseUser : null;

            if ($database !== null && $database->status->isSettled()) {
                $this->databases->deleteDatabase($database, $actor);
            }

            if ($databaseUser !== null && $databaseUser->status->isSettled()) {
                $this->databases->deleteUser($databaseUser, $actor);
            }

            $this->audit->record('app.deleted', $app, [
                'app' => $app->recipe->label(),
                'domain' => $domain->name,
                'folder' => $app->path(),
                'database' => $database?->name,
            ], $actor);
        });
    }

    /**
     * The account's domains an app can be installed for: active domains and
     * subdomains that run PHP and serve nothing else yet (no app, Node.js or
     * Python app, or WordPress site).
     *
     * @return Collection<int, Domain>
     */
    public function domainsFor(User $account): Collection
    {
        return $account->domains()
            ->where('type', '!=', DomainType::Pointer)
            ->where('status', DomainStatus::Active)
            ->where('php_enabled', true)
            ->whereDoesntHave('appInstallation')
            ->whereDoesntHave('nodeApp')
            ->whereDoesntHave('pythonApp')
            ->whereDoesntHave('wordpressSites')
            ->orderBy('name')
            ->get();
    }

    /**
     * The installed PHP versions recipe runs on, oldest first.
     *
     * @return list<string>
     */
    public function phpVersionsFor(AppRecipe $recipe): array
    {
        return array_values(array_filter(
            $this->phpVersions->available(),
            fn (string $version): bool => version_compare($version, $recipe->minimumPhp(), '>='),
        ));
    }

    /**
     * @throws ValidationException
     */
    private function ensureDomainCanServeAnApp(User $account, Domain $domain): void
    {
        $message = match (true) {
            $domain->user_id !== $account->id => __('This domain is not part of the account.'),
            $domain->type === DomainType::Pointer => __('A pointer has no website folder of its own; install the app on its domain.'),
            $domain->status !== DomainStatus::Active => __('This domain is still being set up or is already being deleted.'),
            $domain->appInstallation()->exists() => __('This domain serves an app already.'),
            $domain->nodeApp()->exists() => __('This domain runs a Node.js app; turn the app off before installing another.'),
            $domain->pythonApp()->exists() => __('This domain runs a Python app; turn the app off before installing another.'),
            $domain->wordpressSites()->exists() => __('This domain has a WordPress site, which the app would take the place of.'),
            ! $domain->php_enabled => __('Turn PHP on for this domain before installing an app.'),
            default => null,
        };

        if ($message !== null) {
            throw ValidationException::withMessages(['domain_id' => $message]);
        }
    }

    /**
     * @throws ValidationException
     */
    private function ensureAccountIsActive(User $account, string $errorKey): void
    {
        if (! $account->hasRole(Role::User) || $account->status !== AccountStatus::Active) {
            throw ValidationException::withMessages([
                $errorKey => __('Apps can only be changed while the account is active.'),
            ]);
        }
    }
}
