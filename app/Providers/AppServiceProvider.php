<?php

namespace App\Providers;

use App\Agent\AgentClient;
use App\Agent\FakeAgentClient;
use App\Agent\SocketAgentClient;
use App\Models\LoginKey;
use App\Services\LoginKeyService;
use App\Services\ServerSettingsService;
use Carbon\CarbonImmutable;
use Illuminate\Cache\RateLimiting\Limit;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\App;
use Illuminate\Support\Facades\Auth;
use Illuminate\Support\Facades\Date;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\RateLimiter;
use Illuminate\Support\Facades\Vite;
use Illuminate\Support\ServiceProvider;
use Illuminate\Validation\Rules\Password;
use InvalidArgumentException;

class AppServiceProvider extends ServiceProvider
{
    /**
     * Register any application services.
     */
    public function register(): void
    {
        $this->app->singleton(AgentClient::class, fn (): AgentClient => match (config('agent.driver')) {
            'fake' => new FakeAgentClient,
            'socket' => new SocketAgentClient(config('agent.socket'), config('agent.timeout')),
            default => throw new InvalidArgumentException('Unsupported agent driver ['.config('agent.driver').'].'),
        });
    }

    /**
     * Bootstrap any application services.
     */
    public function boot(): void
    {
        $this->configureDefaults();
        $this->configureApi();
        $this->configureMail();
        $this->configureLocale();
    }

    /**
     * Artisan commands, the scheduler and the queue workers work for no
     * account, so what they write (a stored error, say) is in the server's
     * default language, which the admin may have changed from the
     * installer's APP_LOCALE. Web requests get theirs from SetLocale; alerts
     * are written in each recipient's language. Guarded like the mail
     * settings, for a fresh install without a settings table.
     */
    protected function configureLocale(): void
    {
        if (! $this->app->runningInConsole()) {
            return;
        }

        try {
            App::setLocale($this->app->make(ServerSettingsService::class)->defaultLocale());
        } catch (\Throwable) {
            // Keep the installer's APP_LOCALE.
        }
    }

    /**
     * Point the panel's mailer at a custom SMTP server when the admin has
     * enabled one in Server Settings; otherwise leave the built-in mailer the
     * installer configured. Guarded so a fresh install (no settings table yet)
     * or a bad stored value never breaks the boot.
     */
    protected function configureMail(): void
    {
        try {
            $this->app->make(ServerSettingsService::class)->applyMailConfig();
        } catch (\Throwable) {
            // Keep the installer-configured mailer.
        }
    }

    /**
     * The API: requests authenticate with a login key as a bearer token
     * (AuthenticateWithLoginKey, which sets the user of the "api" guard),
     * 120 requests a minute per key.
     */
    protected function configureApi(): void
    {
        Auth::viaRequest('login-key', LoginKeyService::authenticate(...));

        RateLimiter::for('api', function (Request $request): Limit {
            $key = $request->attributes->get('login_key');

            return Limit::perMinute(120)->by($key instanceof LoginKey ? 'login-key:'.$key->id : 'ip:'.$request->ip());
        });

        // A Git webhook: 30 deliveries a minute per webhook (pushes in a burst
        // are merged into one deploy anyway), 120 per address.
        RateLimiter::for('git-webhook', fn (Request $request): array => [
            Limit::perMinute(30)->by('git-webhook:'.(string) $request->route('token')),
            Limit::perMinute(120)->by('git-webhook-ip:'.$request->ip()),
        ]);
    }

    /**
     * Configure default behaviors for production-ready applications.
     */
    protected function configureDefaults(): void
    {
        Date::use(CarbonImmutable::class);

        // Built front-end files live in public/assets and are served at
        // /assets/<file> (buildDirectory in vite.config.ts).
        Vite::useBuildDirectory('assets');

        DB::prohibitDestructiveCommands(
            app()->isProduction(),
        );

        Password::defaults(fn (): ?Password => app()->isProduction()
            ? Password::min(12)
                ->mixedCase()
                ->letters()
                ->numbers()
                ->symbols()
                ->uncompromised()
            : null,
        );
    }
}
