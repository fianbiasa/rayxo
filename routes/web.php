<?php

use App\Http\Controllers\Admin\AccountController;
use App\Http\Controllers\Admin\AccountImportController;
use App\Http\Controllers\Admin\AntivirusController;
use App\Http\Controllers\Admin\AuditLogController;
use App\Http\Controllers\Admin\BrandingController;
use App\Http\Controllers\Admin\BruteForceController;
use App\Http\Controllers\Admin\DnsClusterController;
use App\Http\Controllers\Admin\DnsController as AdminDnsController;
use App\Http\Controllers\Admin\DnsServer\DomainController as DnsServerDomainController;
use App\Http\Controllers\Admin\DnsServer\InfoPageController as DnsServerInfoPageController;
use App\Http\Controllers\Admin\DnsServer\ServerController as DnsServerServerController;
use App\Http\Controllers\Admin\FirewallController;
use App\Http\Controllers\Admin\IpAddressController;
use App\Http\Controllers\Admin\LoginHistoryController;
use App\Http\Controllers\Admin\MailQueueController;
use App\Http\Controllers\Admin\PackageController;
use App\Http\Controllers\Admin\ProcessController;
use App\Http\Controllers\Admin\RemoteBackupController;
use App\Http\Controllers\Admin\ResellerDnsTemplateController;
use App\Http\Controllers\Admin\ResellerPackageController;
use App\Http\Controllers\Admin\SecurityAuditController;
use App\Http\Controllers\Admin\ServerBackupController;
use App\Http\Controllers\Admin\ServerSettingController;
use App\Http\Controllers\Admin\ServiceController;
use App\Http\Controllers\Admin\SoftwareController;
use App\Http\Controllers\Admin\StatisticsController;
use App\Http\Controllers\Admin\SystemBackupController;
use App\Http\Controllers\Admin\SystemFileController;
use App\Http\Controllers\Admin\TaskController;
use App\Http\Controllers\Admin\TransferController;
use App\Http\Controllers\Admin\WebsiteConfigController;
use App\Http\Controllers\Admin\WordpressController as AdminWordpressController;
use App\Http\Controllers\AnnouncementController;
use App\Http\Controllers\AppController;
use App\Http\Controllers\BackupController;
use App\Http\Controllers\CatchAllController;
use App\Http\Controllers\CertificateRequestController;
use App\Http\Controllers\CronJobController;
use App\Http\Controllers\DashboardController;
use App\Http\Controllers\DatabaseController;
use App\Http\Controllers\DatabaseToolsController;
use App\Http\Controllers\DatabaseUserController;
use App\Http\Controllers\DnsController;
use App\Http\Controllers\DnsPropagationController;
use App\Http\Controllers\DnssecController;
use App\Http\Controllers\DomainController;
use App\Http\Controllers\DomainLogController;
use App\Http\Controllers\DomainNginxController;
use App\Http\Controllers\DomainWebSettingsController;
use App\Http\Controllers\EmailController;
use App\Http\Controllers\FileManagerController;
use App\Http\Controllers\FtpAccountController;
use App\Http\Controllers\GitRepositoryController;
use App\Http\Controllers\ImpersonationController;
use App\Http\Controllers\LocaleController;
use App\Http\Controllers\LoginLinkController;
use App\Http\Controllers\MailboxRulesController;
use App\Http\Controllers\MailClientConfigController;
use App\Http\Controllers\MailDnsCheckController;
use App\Http\Controllers\MailForwarderController;
use App\Http\Controllers\MailModeController;
use App\Http\Controllers\MailSslController;
use App\Http\Controllers\MailTraceController;
use App\Http\Controllers\NodeAppController;
use App\Http\Controllers\PhpMyAdminController;
use App\Http\Controllers\PointerController;
use App\Http\Controllers\PostgresController;
use App\Http\Controllers\PostgresToolsController;
use App\Http\Controllers\PostgresUserController;
use App\Http\Controllers\PythonAppController;
use App\Http\Controllers\RedisController;
use App\Http\Controllers\SftpPasswordController;
use App\Http\Controllers\SshController;
use App\Http\Controllers\SubdomainController;
use App\Http\Controllers\TerminalController;
use App\Http\Controllers\TicketController;
use App\Http\Controllers\UrlRedirectController;
use App\Http\Controllers\WebmailController;
use App\Http\Controllers\WordpressController;
use App\Http\Controllers\WorkerController;
use App\Services\BackupService;
use Illuminate\Foundation\Http\Middleware\PreventRequestForgery;
use Illuminate\Support\Facades\Route;

Route::get('login-link/{token}', [LoginLinkController::class, 'show'])
    ->where('token', '[A-Za-z0-9]{64}')
    ->middleware('throttle:30,1,login-link')
    ->name('login-link');

// Confirming a login link while already signed in: a CSRF-protected POST, so
// a GET cannot swap an open session (login CSRF).
Route::post('login-link/{token}', [LoginLinkController::class, 'confirm'])
    ->where('token', '[A-Za-z0-9]{64}')
    ->middleware('throttle:30,1,login-link')
    ->name('login-link.confirm');

Route::redirect('/', '/dashboard')->name('home');

// The language of the panel: a guest's lasts in a cookie, a signed-in
// account's is saved on it too.
Route::put('locale', [LocaleController::class, 'update'])
    ->middleware('throttle:30,1,locale')
    ->name('locale.update');

// What mail apps look up on their own for an address of a domain whose mail
// this server takes: Thunderbird (autoconfig.<domain>) and Outlook (sent to
// the hostname by _autodiscover._tcp). Nginx passes them on from port 80 of
// any name and from the hostname's port 443.
Route::get('mail/config-v1.1.xml', [MailClientConfigController::class, 'autoconfig'])
    ->middleware('throttle:60,1,mail-autoconfig')
    ->name('mail-client.autoconfig');
Route::get('.well-known/autoconfig/mail/config-v1.1.xml', [MailClientConfigController::class, 'autoconfig'])
    ->middleware('throttle:60,1,mail-autoconfig')
    ->name('mail-client.autoconfig.well-known');
Route::match(['get', 'post'], 'autodiscover/autodiscover.xml', [MailClientConfigController::class, 'autodiscover'])
    ->middleware('throttle:60,1,mail-autodiscover')
    ->withoutMiddleware(PreventRequestForgery::class)
    ->name('mail-client.autodiscover');

// A reseller's logo, shown on its accounts' pages and before they sign in.
Route::get('branding/{resellerSetting}/logo', [BrandingController::class, 'logo'])
    ->middleware('throttle:120,1,branding-logo')
    ->name('branding.logo');

Route::middleware(['auth', 'verified'])->group(function () {
    Route::get('dashboard', DashboardController::class)->name('dashboard');

    // Tickets go from an account to whoever looks after it; messages to
    // many accounts come from administrators and resellers.
    Route::get('tickets', [TicketController::class, 'index'])->name('tickets.index');
    Route::post('tickets', [TicketController::class, 'store'])->middleware('throttle:10,1,tickets')->name('tickets.store');
    Route::get('tickets/{ticket}', [TicketController::class, 'show'])->name('tickets.show');
    Route::post('tickets/{ticket}/messages', [TicketController::class, 'reply'])->middleware('throttle:30,1,ticket-replies')->name('tickets.reply');
    Route::get('tickets/{ticket}/attachments/{attachment}', [TicketController::class, 'attachment'])->scopeBindings()->name('tickets.attachment');
    Route::post('tickets/{ticket}/close', [TicketController::class, 'close'])->name('tickets.close');
    Route::post('tickets/{ticket}/reopen', [TicketController::class, 'reopen'])->name('tickets.reopen');
    Route::get('announcements', [AnnouncementController::class, 'index'])->name('announcements.index');
    Route::post('announcements', [AnnouncementController::class, 'store'])->middleware(['role:admin,reseller', 'throttle:5,1,announcements'])->name('announcements.store');

    Route::middleware('role:user')->group(function () {
        Route::get('domains', [DomainController::class, 'index'])->name('domains.index');
        Route::post('domains', [DomainController::class, 'store'])->name('domains.store');
        Route::delete('domains/{domain}', [DomainController::class, 'destroy'])->name('domains.destroy');
        Route::post('domains/{domain}/ssl', [DomainController::class, 'requestSsl'])->name('domains.ssl.store');
        Route::delete('domains/{domain}/ssl', [DomainController::class, 'removeSsl'])->name('domains.ssl.destroy');
        Route::post('domains/{domain}/certificate', [DomainController::class, 'installCertificate'])->name('domains.certificate.store');
        Route::post('domains/{domain}/certificate-request', [CertificateRequestController::class, 'store'])->name('domains.certificate-request.store');
        Route::delete('domains/{domain}/certificate-request', [CertificateRequestController::class, 'destroy'])->name('domains.certificate-request.destroy');
        Route::post('domains/{domain}/self-signed-certificate', [CertificateRequestController::class, 'selfSigned'])->name('domains.self-signed-certificate.store');
        Route::put('domains/{domain}/force-https', [DomainController::class, 'updateForceHttps'])->name('domains.force-https.update');
        Route::put('domains/{domain}/www', [DomainController::class, 'updateWww'])->name('domains.www.update');
        Route::put('domains/{domain}/php-enabled', [DomainController::class, 'updatePhpEnabled'])->name('domains.php-enabled.update');
        Route::put('domains/{domain}/document-root', [DomainController::class, 'updateDocumentRoot'])->name('domains.document-root.update');
        Route::put('domains/{domain}/php', [DomainController::class, 'updatePhpVersion'])->name('domains.php.update');
        Route::put('domains/{domain}/php-settings', [DomainController::class, 'updatePhpSettings'])->name('domains.php-settings.update');
        Route::get('domains/{domain}/web', [DomainWebSettingsController::class, 'show'])->name('domains.web.show');
        Route::get('domains/{domain}/nginx', [DomainNginxController::class, 'show'])->name('domains.nginx.show');
        Route::put('domains/{domain}/nginx/headers', [DomainNginxController::class, 'updateHeaders'])->name('domains.nginx.headers.update');
        Route::put('domains/{domain}/nginx/routes', [DomainNginxController::class, 'updateRoutes'])->name('domains.nginx.routes.update');
        Route::put('domains/{domain}/nginx/static-folders', [DomainNginxController::class, 'updateStaticFolders'])->name('domains.nginx.static-folders.update');
        Route::put('domains/{domain}/nginx/limits', [DomainNginxController::class, 'updateLimits'])->name('domains.nginx.limits.update');
        Route::get('domains/{domain}/logs', [DomainLogController::class, 'show'])->middleware('throttle:60,1,domain-logs')->name('domains.logs.show');
        Route::get('domains/{domain}/logs/download', [DomainLogController::class, 'download'])->middleware('throttle:10,1,domain-log-download')->name('domains.logs.download');
        Route::get('domains/{domain}/statistics', [DomainLogController::class, 'statistics'])->middleware('throttle:10,1,domain-statistics')->name('domains.statistics');
        Route::put('domains/{domain}/error-pages/{status}', [DomainWebSettingsController::class, 'saveErrorPage'])->whereIn('status', ['400', '401', '403', '404', '500', '503'])->name('domains.error-pages.update');
        Route::delete('domains/{domain}/error-pages/{status}', [DomainWebSettingsController::class, 'removeErrorPage'])->whereIn('status', ['400', '401', '403', '404', '500', '503'])->name('domains.error-pages.destroy');
        Route::post('domains/{domain}/protected-directories', [DomainWebSettingsController::class, 'protectDirectory'])->name('domains.protected-directories.store');
        Route::scopeBindings()->group(function () {
            Route::delete('domains/{domain}/protected-directories/{protectedDirectory}', [DomainWebSettingsController::class, 'unprotectDirectory'])->name('domains.protected-directories.destroy');
            Route::post('domains/{domain}/protected-directories/{protectedDirectory}/logins', [DomainWebSettingsController::class, 'addLogin'])->name('domains.protected-directories.logins.store');
            Route::put('domains/{domain}/protected-directories/{protectedDirectory}/logins/{login}', [DomainWebSettingsController::class, 'changeLoginPassword'])->name('domains.protected-directories.logins.update');
            Route::delete('domains/{domain}/protected-directories/{protectedDirectory}/logins/{login}', [DomainWebSettingsController::class, 'removeLogin'])->name('domains.protected-directories.logins.destroy');
        });
        Route::put('domains/{domain}/hotlink', [DomainWebSettingsController::class, 'updateHotlink'])->name('domains.hotlink.update');
        Route::put('domains/{domain}/mime-types', [DomainWebSettingsController::class, 'updateMimeTypes'])->name('domains.mime-types.update');
        Route::put('domains/{domain}/php-extensions', [DomainWebSettingsController::class, 'updatePhpExtensions'])->name('domains.php-extensions.update');
        Route::put('domains/{domain}/cgi', [DomainWebSettingsController::class, 'updateCgi'])->name('domains.cgi.update');
        Route::put('domains/{domain}/proc-open', [DomainWebSettingsController::class, 'updateProcOpen'])->name('domains.proc-open.update');
        Route::put('domains/{domain}/modsecurity', [DomainWebSettingsController::class, 'updateModSecurity'])->name('domains.modsecurity.update');
        Route::put('domains/{domain}/limits', [DomainWebSettingsController::class, 'updateLimits'])->name('domains.limits.update');
        Route::post('domains/{domain}/node-app', [NodeAppController::class, 'store'])->name('domains.node-app.store');
        Route::put('domains/{domain}/node-app', [NodeAppController::class, 'update'])->name('domains.node-app.update');
        Route::delete('domains/{domain}/node-app', [NodeAppController::class, 'destroy'])->name('domains.node-app.destroy');
        Route::post('domains/{domain}/node-app/restart', [NodeAppController::class, 'restart'])->middleware('throttle:10,1,node-app-restart')->name('domains.node-app.restart');
        Route::post('domains/{domain}/python-app', [PythonAppController::class, 'store'])->name('domains.python-app.store');
        Route::put('domains/{domain}/python-app', [PythonAppController::class, 'update'])->name('domains.python-app.update');
        Route::delete('domains/{domain}/python-app', [PythonAppController::class, 'destroy'])->name('domains.python-app.destroy');
        Route::post('domains/{domain}/python-app/restart', [PythonAppController::class, 'restart'])->middleware('throttle:10,1,python-app-restart')->name('domains.python-app.restart');
        Route::post('domains/{domain}/python-app/packages', [PythonAppController::class, 'packages'])->middleware('throttle:5,1,python-app-packages')->name('domains.python-app.packages');
        Route::get('databases', [DatabaseController::class, 'index'])->name('databases.index');
        Route::post('databases', [DatabaseController::class, 'store'])->name('databases.store');
        Route::delete('databases/{database}', [DatabaseController::class, 'destroy'])->name('databases.destroy');
        Route::get('databases/{database}/export', [DatabaseToolsController::class, 'export'])->middleware('throttle:10,1,database-export')->name('databases.export');
        Route::post('databases/{database}/import', [DatabaseToolsController::class, 'import'])->name('databases.import');
        Route::post('databases/{database}/maintenance', [DatabaseToolsController::class, 'maintain'])->middleware('throttle:20,1,database-maintenance')->name('databases.maintenance');
        Route::post('database-remote-hosts', [DatabaseToolsController::class, 'storeRemoteHost'])->name('database-remote-hosts.store');
        Route::delete('database-remote-hosts/{databaseRemoteHost}', [DatabaseToolsController::class, 'destroyRemoteHost'])->name('database-remote-hosts.destroy');
        Route::post('databases/phpmyadmin', PhpMyAdminController::class)->middleware('throttle:10,1')->name('databases.phpmyadmin');
        Route::post('database-users', [DatabaseUserController::class, 'store'])->name('database-users.store');
        Route::put('database-users/{databaseUser}', [DatabaseUserController::class, 'update'])->name('database-users.update');
        Route::delete('database-users/{databaseUser}', [DatabaseUserController::class, 'destroy'])->name('database-users.destroy');
        Route::get('redis', [RedisController::class, 'index'])->name('redis.index');
        Route::post('redis', [RedisController::class, 'store'])->name('redis.store');
        Route::delete('redis', [RedisController::class, 'destroy'])->name('redis.destroy');
        Route::post('redis/rotate', [RedisController::class, 'rotate'])->middleware('throttle:10,1,redis-rotate')->name('redis.rotate');
        Route::get('wordpress', [WordpressController::class, 'index'])->name('wordpress.index');
        Route::post('wordpress', [WordpressController::class, 'store'])->middleware('throttle:10,1,wordpress-install')->name('wordpress.store');
        Route::post('wordpress/scan', [WordpressController::class, 'scan'])->middleware('throttle:6,1,wordpress-scan')->name('wordpress.scan');
        Route::post('wordpress/{wordpressSite}/refresh', [WordpressController::class, 'refresh'])->middleware('throttle:20,1,wordpress-refresh')->name('wordpress.refresh');
        Route::post('wordpress/{wordpressSite}/update', [WordpressController::class, 'update'])->middleware('throttle:10,1,wordpress-update')->name('wordpress.update');
        Route::put('wordpress/{wordpressSite}/password', [WordpressController::class, 'password'])->middleware('throttle:10,1,wordpress-password')->name('wordpress.password');
        Route::put('wordpress/{wordpressSite}/maintenance', [WordpressController::class, 'maintenance'])->middleware('throttle:20,1,wordpress-maintenance')->name('wordpress.maintenance');
        Route::delete('wordpress/{wordpressSite}', [WordpressController::class, 'destroy'])->name('wordpress.destroy');
        Route::post('wordpress/{wordpressSite}/staging', [WordpressController::class, 'staging'])->middleware('throttle:6,1,wordpress-staging')->name('wordpress.staging');
        Route::post('wordpress/{wordpressSite}/push', [WordpressController::class, 'push'])->middleware('throttle:6,1,wordpress-push')->name('wordpress.push');
        Route::put('wordpress/{wordpressSite}/auto-update', [WordpressController::class, 'autoUpdate'])->name('wordpress.auto-update');
        Route::get('apps', [AppController::class, 'index'])->name('apps.index');
        Route::post('apps', [AppController::class, 'store'])->middleware('throttle:10,1,app-install')->name('apps.store');
        Route::delete('apps/{appInstallation}', [AppController::class, 'destroy'])->name('apps.destroy');
        Route::get('postgres', [PostgresController::class, 'index'])->name('postgres.index');
        Route::post('postgres', [PostgresController::class, 'store'])->name('postgres.store');
        Route::delete('postgres/{postgresDatabase}', [PostgresController::class, 'destroy'])->name('postgres.destroy');
        Route::get('postgres/{postgresDatabase}/export', [PostgresToolsController::class, 'export'])->middleware('throttle:10,1,postgres-export')->name('postgres.export');
        Route::post('postgres/{postgresDatabase}/import', [PostgresToolsController::class, 'import'])->name('postgres.import');
        Route::post('postgres-users', [PostgresUserController::class, 'store'])->name('postgres-users.store');
        Route::post('postgres-users/{postgresUser}/rotate', [PostgresUserController::class, 'rotate'])->middleware('throttle:10,1,postgres-rotate')->name('postgres-users.rotate');
        Route::delete('postgres-users/{postgresUser}', [PostgresUserController::class, 'destroy'])->name('postgres-users.destroy');
        Route::get('email', [EmailController::class, 'index'])->name('email.index');
        Route::post('email', [EmailController::class, 'store'])->name('email.store');
        Route::put('email/{mailbox}', [EmailController::class, 'update'])->name('email.update');
        Route::delete('email/{mailbox}', [EmailController::class, 'destroy'])->name('email.destroy');
        Route::post('email/{mailbox}/webmail', WebmailController::class)->middleware('throttle:10,1')->name('email.webmail');
        Route::post('email/forwarders', [MailForwarderController::class, 'store'])->name('email.forwarders.store');
        Route::put('email/forwarders/{mailForwarder}', [MailForwarderController::class, 'update'])->name('email.forwarders.update');
        Route::delete('email/forwarders/{mailForwarder}', [MailForwarderController::class, 'destroy'])->name('email.forwarders.destroy');
        Route::put('email/catch-all/{mailDomain}', CatchAllController::class)->name('email.catch-all.update');
        Route::put('email/mode/{domain}', MailModeController::class)->name('email.mode.update');
        Route::post('email/ssl/{mailDomain}', MailSslController::class)->middleware('throttle:6,1')->name('email.ssl.store');
        Route::get('email/dns-check/{mailDomain}', MailDnsCheckController::class)
            ->middleware('throttle:20,1')
            ->name('email.dns-check');
        Route::get('email-delivery', [MailTraceController::class, 'index'])->middleware('throttle:60,1,email-delivery')->name('email-delivery.index');
        Route::get('email/{mailbox}/rules', [MailboxRulesController::class, 'show'])->name('email.rules');
        Route::put('email/{mailbox}/autoreply', [MailboxRulesController::class, 'updateAutoreply'])->name('email.autoreply.update');
        Route::put('email/{mailbox}/spam', [MailboxRulesController::class, 'updateSpam'])->name('email.spam.update');
        Route::post('email/{mailbox}/filters', [MailboxRulesController::class, 'storeFilter'])->name('email.filters.store');
        Route::delete('email/filters/{mailFilter}', [MailboxRulesController::class, 'destroyFilter'])->name('email.filters.destroy');
        Route::get('dns', [DnsController::class, 'index'])->name('dns.index');
        Route::post('dns/{dnsZone}/records', [DnsController::class, 'store'])->name('dns.records.store');
        Route::put('dns/records/{dnsRecord}', [DnsController::class, 'update'])->name('dns.records.update');
        Route::delete('dns/records/{dnsRecord}', [DnsController::class, 'destroy'])->name('dns.records.destroy');
        Route::post('dns/{dnsZone}/reset', [DnsController::class, 'reset'])->name('dns.reset');
        Route::post('dns/{dnsZone}/dnssec', [DnssecController::class, 'store'])->middleware('throttle:20,1,dnssec')->name('dns.dnssec.store');
        Route::delete('dns/{dnsZone}/dnssec', [DnssecController::class, 'destroy'])->middleware('throttle:20,1,dnssec')->name('dns.dnssec.destroy');
        Route::get('dns/{dnsZone}/propagation', [DnsPropagationController::class, 'zone'])->middleware('throttle:20,1,dns-propagation')->name('dns.propagation.zone');
        Route::get('dns/records/{dnsRecord}/propagation', [DnsPropagationController::class, 'record'])->middleware('throttle:20,1,dns-propagation')->name('dns.propagation.record');
        Route::get('backups', [BackupController::class, 'index'])->name('backups.index');
        Route::post('backups', [BackupController::class, 'store'])->middleware('throttle:10,1,backups')->name('backups.store');
        Route::post('backups/{name}/restore', [BackupController::class, 'restore'])->where('name', BackupService::NAME_PATTERN)->middleware('throttle:10,1,backups')->name('backups.restore');
        Route::delete('backups/{name}', [BackupController::class, 'destroy'])->where('name', BackupService::NAME_PATTERN)->name('backups.destroy');
        Route::get('cron-jobs', [CronJobController::class, 'index'])->name('cron-jobs.index');
        Route::post('cron-jobs', [CronJobController::class, 'store'])->name('cron-jobs.store');
        Route::put('cron-jobs/email', [CronJobController::class, 'updateEmail'])->name('cron-jobs.email.update');
        Route::put('cron-jobs/{cronJob}', [CronJobController::class, 'update'])->name('cron-jobs.update');
        Route::delete('cron-jobs/{cronJob}', [CronJobController::class, 'destroy'])->name('cron-jobs.destroy');
        Route::get('background-processes', [WorkerController::class, 'index'])->name('workers.index');
        Route::post('background-processes', [WorkerController::class, 'store'])->middleware('throttle:30,1,workers')->name('workers.store');
        Route::put('background-processes/{worker}', [WorkerController::class, 'update'])->middleware('throttle:30,1,workers')->name('workers.update');
        Route::delete('background-processes/{worker}', [WorkerController::class, 'destroy'])->name('workers.destroy');
        Route::put('background-processes/{worker}/enabled', [WorkerController::class, 'toggle'])->middleware('throttle:30,1,workers')->name('workers.toggle');
        Route::post('background-processes/{worker}/restart', [WorkerController::class, 'restart'])->middleware('throttle:30,1,workers')->name('workers.restart');
        Route::get('git', [GitRepositoryController::class, 'index'])->name('git.index');
        Route::post('git', [GitRepositoryController::class, 'store'])->middleware('throttle:20,1,git')->name('git.store');
        Route::put('git/{gitRepository}', [GitRepositoryController::class, 'update'])->name('git.update');
        Route::delete('git/{gitRepository}', [GitRepositoryController::class, 'destroy'])->name('git.destroy');
        Route::post('git/{gitRepository}/deploy', [GitRepositoryController::class, 'deploy'])->middleware('throttle:30,1,git-deploy')->name('git.deploy');
        Route::post('git/{gitRepository}/webhook', [GitRepositoryController::class, 'renewWebhook'])->middleware('throttle:10,1,git')->name('git.webhook.renew');
        Route::post('git/{gitRepository}/key', [GitRepositoryController::class, 'replaceKey'])->middleware('throttle:10,1,git')->name('git.key.replace');
        Route::put('sftp-password', [SftpPasswordController::class, 'update'])->middleware('throttle:10,1')->name('sftp-password.update');
        Route::delete('sftp-password', [SftpPasswordController::class, 'destroy'])->name('sftp-password.destroy');
        Route::get('ssh', [SshController::class, 'index'])->name('ssh.index');
        Route::put('ssh/access', [SshController::class, 'updateAccess'])->middleware('throttle:10,1,ssh-access')->name('ssh.access.update');
        Route::post('ssh/keys', [SshController::class, 'storeKey'])->middleware('throttle:20,1,ssh-keys')->name('ssh.keys.store');
        Route::delete('ssh/keys/{sshKey}', [SshController::class, 'destroyKey'])->name('ssh.keys.destroy');
        Route::get('terminal', [TerminalController::class, 'index'])->name('terminal.index');
        Route::post('terminal/ticket', [TerminalController::class, 'store'])->middleware('throttle:20,1,terminal')->name('terminal.ticket');
        Route::get('ftp', [FtpAccountController::class, 'index'])->name('ftp.index');
        Route::post('ftp', [FtpAccountController::class, 'store'])->name('ftp.store');
        Route::put('ftp/{ftpAccount}', [FtpAccountController::class, 'update'])->name('ftp.update');
        Route::delete('ftp/{ftpAccount}', [FtpAccountController::class, 'destroy'])->name('ftp.destroy');

        Route::prefix('files')->name('files.')->controller(FileManagerController::class)->group(function () {
            Route::get('/', 'index')->name('index');
            Route::get('sizes', 'sizes')->middleware('throttle:20,1,file-sizes')->name('sizes');
            Route::get('edit', 'edit')->name('edit');
            Route::put('content', 'save')->name('save');
            Route::post('create', 'create')->name('create');
            Route::post('rename', 'rename')->name('rename');
            Route::post('transfer', 'transfer')->name('transfer');
            Route::post('delete', 'delete')->name('delete');
            Route::post('permissions', 'permissions')->name('permissions');
            Route::post('compress', 'compress')->name('compress');
            Route::post('extract', 'extract')->name('extract');
            Route::get('search', 'search')->middleware('throttle:60,1')->name('search');
            Route::post('size', 'size')->middleware('throttle:60,1')->name('size');
            Route::post('upload', 'upload')->middleware('throttle:600,1')->name('upload');
            Route::get('download', 'download')->name('download');
            Route::get('preview', 'preview')->name('preview');
            Route::get('trash', 'trash')->name('trash');
            Route::post('trash/restore', 'restore')->name('restore');
            Route::post('trash/purge', 'purge')->name('purge');
        });
        Route::post('subdomains', [SubdomainController::class, 'store'])->name('subdomains.store');
        Route::post('pointers', [PointerController::class, 'store'])->name('pointers.store');
        Route::get('redirects', [UrlRedirectController::class, 'index'])->name('redirects.index');
        Route::post('redirects', [UrlRedirectController::class, 'store'])->name('redirects.store');
        Route::delete('redirects/{urlRedirect}', [UrlRedirectController::class, 'destroy'])->name('redirects.destroy');
    });

    // A reseller's area: the hosting accounts it owns and its own packages,
    // on the same controllers as the administrators', limited to what the
    // reseller owns (see UserPolicy and PackagePolicy).
    Route::middleware('role:reseller')->prefix('reseller')->name('reseller.')->group(function () {
        Route::get('accounts', [AccountController::class, 'index'])->name('accounts.index');
        Route::get('accounts/create', [AccountController::class, 'create'])->name('accounts.create');
        Route::post('accounts', [AccountController::class, 'store'])->name('accounts.store');
        Route::post('accounts/bulk', [AccountController::class, 'bulk'])->name('accounts.bulk');
        Route::post('accounts/{account}/suspend', [AccountController::class, 'suspend'])->name('accounts.suspend');
        Route::post('accounts/{account}/unsuspend', [AccountController::class, 'unsuspend'])->name('accounts.unsuspend');
        Route::put('accounts/{account}/package', [AccountController::class, 'updatePackage'])->name('accounts.package.update');
        Route::put('accounts/{account}/addresses', [AccountController::class, 'updateAddresses'])->name('accounts.addresses.update');
        Route::delete('accounts/{account}', [AccountController::class, 'destroy'])->name('accounts.destroy');
        Route::post('accounts/{account}/login-as', [ImpersonationController::class, 'store'])
            ->middleware('throttle:30,1,login-as')
            ->name('accounts.login-as');
        Route::get('ip-addresses', [IpAddressController::class, 'index'])->name('ip-addresses.index');
        Route::put('ip-addresses/{ipAddress}', [IpAddressController::class, 'update'])->name('ip-addresses.update');
        Route::get('dns-template', [ResellerDnsTemplateController::class, 'index'])->name('dns-template.index');
        Route::post('dns-template', [ResellerDnsTemplateController::class, 'store'])->name('dns-template.store');
        Route::post('dns-template/copy', [ResellerDnsTemplateController::class, 'copy'])->name('dns-template.copy');
        Route::post('dns-template/reset', [ResellerDnsTemplateController::class, 'reset'])->name('dns-template.reset');
        Route::put('dns-template/{dnsTemplateRecord}', [ResellerDnsTemplateController::class, 'update'])->name('dns-template.update');
        Route::delete('dns-template/{dnsTemplateRecord}', [ResellerDnsTemplateController::class, 'destroy'])->name('dns-template.destroy');
        Route::get('branding', [BrandingController::class, 'edit'])->name('branding.edit');
        Route::post('branding', [BrandingController::class, 'update'])->middleware('throttle:30,1,branding')->name('branding.update');
        Route::put('branding/nameservers', [BrandingController::class, 'updateNameservers'])->middleware('throttle:30,1,branding')->name('branding.nameservers.update');
        Route::put('branding/login-domain', [BrandingController::class, 'updateLoginDomain'])->middleware('throttle:10,1,branding-login-domain')->name('branding.login-domain.update');
        Route::get('packages', [PackageController::class, 'index'])->name('packages.index');
        Route::get('packages/create', [PackageController::class, 'create'])->name('packages.create');
        Route::post('packages', [PackageController::class, 'store'])->name('packages.store');
        Route::get('packages/{package}/edit', [PackageController::class, 'edit'])->name('packages.edit');
        Route::put('packages/{package}', [PackageController::class, 'update'])->name('packages.update');
        Route::delete('packages/{package}', [PackageController::class, 'destroy'])->name('packages.destroy');
        Route::get('statistics', [StatisticsController::class, 'index'])->name('statistics.index');
        Route::get('login-history', [LoginHistoryController::class, 'index'])->name('login-history.index');
        Route::get('email-delivery', [MailTraceController::class, 'index'])->middleware('throttle:60,1,email-delivery')->name('email-delivery.index');
        Route::get('backups', [ServerBackupController::class, 'index'])->name('backups.index');
        Route::post('backups', [ServerBackupController::class, 'store'])->middleware('throttle:20,1,backup-now')->name('backups.store');
        Route::get('backups/{serverBackup}/download', [ServerBackupController::class, 'download'])->name('backups.download');
        Route::post('backups/{serverBackup}/restore', [ServerBackupController::class, 'restore'])->middleware('throttle:10,1,backup-restore')->name('backups.restore');
        Route::post('backups/{serverBackup}/restore-account', [ServerBackupController::class, 'restoreAccount'])->middleware('throttle:10,1,backup-restore')->name('backups.restore-account');
        Route::post('backups/{serverBackup}/fetch', [RemoteBackupController::class, 'fetch'])->middleware('throttle:10,1,backup-fetch')->name('backups.fetch');
        Route::delete('backups/{serverBackup}', [ServerBackupController::class, 'destroy'])->name('backups.destroy');
    });

    // Back to one's own account after "login as".
    Route::delete('impersonation', [ImpersonationController::class, 'destroy'])->name('impersonation.destroy');

    Route::middleware('role:admin')->prefix('admin')->name('admin.')->group(function () {
        Route::get('accounts', [AccountController::class, 'index'])->name('accounts.index');
        Route::get('accounts/create', [AccountController::class, 'create'])->name('accounts.create');
        Route::post('accounts', [AccountController::class, 'store'])->name('accounts.store');
        Route::post('accounts/bulk', [AccountController::class, 'bulk'])->name('accounts.bulk');
        Route::post('accounts/{account}/suspend', [AccountController::class, 'suspend'])->name('accounts.suspend');
        Route::post('accounts/{account}/unsuspend', [AccountController::class, 'unsuspend'])->name('accounts.unsuspend');
        Route::put('accounts/{account}/package', [AccountController::class, 'updatePackage'])->name('accounts.package.update');
        Route::put('accounts/{account}/addresses', [AccountController::class, 'updateAddresses'])->name('accounts.addresses.update');
        Route::delete('accounts/{account}', [AccountController::class, 'destroy'])->name('accounts.destroy');
        Route::put('accounts/{account}/reseller-package', [AccountController::class, 'updateResellerPackage'])->name('accounts.reseller-package.update');
        Route::put('accounts/{account}/owner', [AccountController::class, 'transfer'])->name('accounts.owner.update');
        Route::post('accounts/{account}/login-as', [ImpersonationController::class, 'store'])
            ->middleware('throttle:30,1,login-as')
            ->name('accounts.login-as');
        Route::get('reseller-packages', [ResellerPackageController::class, 'index'])->name('reseller-packages.index');
        Route::get('reseller-packages/create', [ResellerPackageController::class, 'create'])->name('reseller-packages.create');
        Route::post('reseller-packages', [ResellerPackageController::class, 'store'])->name('reseller-packages.store');
        Route::get('reseller-packages/{resellerPackage}/edit', [ResellerPackageController::class, 'edit'])->name('reseller-packages.edit');
        Route::put('reseller-packages/{resellerPackage}', [ResellerPackageController::class, 'update'])->name('reseller-packages.update');
        Route::delete('reseller-packages/{resellerPackage}', [ResellerPackageController::class, 'destroy'])->name('reseller-packages.destroy');
        Route::get('packages', [PackageController::class, 'index'])->name('packages.index');
        Route::get('packages/create', [PackageController::class, 'create'])->name('packages.create');
        Route::post('packages', [PackageController::class, 'store'])->name('packages.store');
        Route::get('packages/{package}/edit', [PackageController::class, 'edit'])->name('packages.edit');
        Route::put('packages/{package}', [PackageController::class, 'update'])->name('packages.update');
        Route::delete('packages/{package}', [PackageController::class, 'destroy'])->name('packages.destroy');
        Route::get('statistics', [StatisticsController::class, 'index'])->name('statistics.index');
        Route::get('tasks', [TaskController::class, 'index'])->name('tasks.index');
        Route::get('wordpress', [AdminWordpressController::class, 'index'])->name('wordpress.index');
        Route::get('backups', [ServerBackupController::class, 'index'])->name('backups.index');
        Route::put('backups/schedule', [ServerBackupController::class, 'updateSchedule'])->middleware('throttle:20,1,backup-schedule')->name('backups.schedule');
        Route::post('backups/run', [ServerBackupController::class, 'run'])->middleware('throttle:5,1,backup-run')->name('backups.run');
        Route::post('backups/restore-all', [ServerBackupController::class, 'restoreAll'])->middleware('throttle:5,1,backup-restore-all')->name('backups.restore-all');
        Route::post('backups/scan', [ServerBackupController::class, 'scan'])->middleware('throttle:10,1,backup-scan')->name('backups.scan');
        Route::get('transfers', [TransferController::class, 'index'])->name('transfers.index');
        Route::post('transfers/connect', [TransferController::class, 'connect'])->middleware('throttle:10,1,transfer-connect')->name('transfers.connect');
        Route::post('transfers', [TransferController::class, 'store'])->middleware('throttle:5,1,transfer-start')->name('transfers.store');
        Route::get('transfers/imports', [AccountImportController::class, 'index'])->name('transfers.imports.index');
        Route::post('transfers/imports', [AccountImportController::class, 'store'])->middleware('throttle:10,1,account-import')->name('transfers.imports.store');
        Route::put('backups/system/settings', [SystemBackupController::class, 'updateSettings'])->middleware('throttle:20,1,backup-system')->name('backups.system.settings');
        Route::post('backups/system', [SystemBackupController::class, 'store'])->middleware('throttle:5,1,backup-system-now')->name('backups.system.store');
        Route::get('backups/system/{systemBackup}/download', [SystemBackupController::class, 'download'])->middleware('throttle:10,1,backup-system-download')->name('backups.system.download');
        Route::delete('backups/system/{systemBackup}', [SystemBackupController::class, 'destroy'])->name('backups.system.destroy');
        Route::post('backups', [ServerBackupController::class, 'store'])->middleware('throttle:20,1,backup-now')->name('backups.store');
        Route::get('backups/{serverBackup}/download', [ServerBackupController::class, 'download'])->name('backups.download');
        Route::post('backups/{serverBackup}/restore', [ServerBackupController::class, 'restore'])->middleware('throttle:10,1,backup-restore')->name('backups.restore');
        Route::post('backups/{serverBackup}/restore-account', [ServerBackupController::class, 'restoreAccount'])->middleware('throttle:10,1,backup-restore')->name('backups.restore-account');
        Route::post('backups/{serverBackup}/fetch', [RemoteBackupController::class, 'fetch'])->middleware('throttle:10,1,backup-fetch')->name('backups.fetch');
        Route::put('backups/remote', [RemoteBackupController::class, 'update'])->middleware('throttle:20,1,backup-remote')->name('backups.remote.update');
        Route::post('backups/remote/host-key', [RemoteBackupController::class, 'hostKey'])->middleware('throttle:10,1,backup-remote-key')->name('backups.remote.host-key');
        Route::post('backups/remote/test', [RemoteBackupController::class, 'test'])->middleware('throttle:10,1,backup-remote-test')->name('backups.remote.test');
        Route::post('backups/remote/take', [RemoteBackupController::class, 'take'])->middleware('throttle:30,1,backup-remote-take')->name('backups.remote.take');
        Route::post('backups/remote/fetch-newest', [RemoteBackupController::class, 'fetchNewest'])->middleware('throttle:5,1,backup-remote-newest')->name('backups.remote.fetch-newest');
        Route::post('backups/system/{systemBackup}/fetch', [RemoteBackupController::class, 'fetchSystem'])->middleware('throttle:10,1,backup-fetch')->name('backups.system.fetch');
        Route::delete('backups/{serverBackup}', [ServerBackupController::class, 'destroy'])->name('backups.destroy');
        Route::get('audit-logs', [AuditLogController::class, 'index'])->name('audit-logs.index');
        Route::get('login-history', [LoginHistoryController::class, 'index'])->name('login-history.index');
        Route::get('email-delivery', [MailTraceController::class, 'index'])->middleware('throttle:60,1,email-delivery')->name('email-delivery.index');
        Route::get('system-files', [SystemFileController::class, 'index'])->middleware('throttle:60,1,system-files')->name('system-files.index');
        Route::put('system-files', [SystemFileController::class, 'update'])->middleware('throttle:20,1,system-files-write')->name('system-files.update');
        Route::post('system-files/restore', [SystemFileController::class, 'restore'])->middleware('throttle:20,1,system-files-write')->name('system-files.restore');
        Route::get('website-configs', [WebsiteConfigController::class, 'index'])->name('website-configs.index');
        Route::get('website-configs/{domain}', [WebsiteConfigController::class, 'show'])->middleware('throttle:60,1,website-configs')->name('website-configs.show');
        Route::put('website-configs/{domain}', [WebsiteConfigController::class, 'update'])->middleware('throttle:20,1,website-configs-write')->name('website-configs.update');
        Route::get('ip-addresses', [IpAddressController::class, 'index'])->name('ip-addresses.index');
        Route::post('ip-addresses', [IpAddressController::class, 'store'])->middleware('throttle:30,1,ip-addresses')->name('ip-addresses.store');
        Route::put('ip-addresses/{ipAddress}', [IpAddressController::class, 'update'])->name('ip-addresses.update');
        Route::delete('ip-addresses/{ipAddress}', [IpAddressController::class, 'destroy'])->middleware('throttle:30,1,ip-addresses')->name('ip-addresses.destroy');
        Route::get('services', [ServiceController::class, 'index'])->name('services.index');
        Route::get('brute-force', [BruteForceController::class, 'index'])->middleware('throttle:60,1,admin-brute-force')->name('brute-force.index');
        Route::post('brute-force/unban', [BruteForceController::class, 'unban'])->middleware('throttle:30,1,admin-brute-force-unban')->name('brute-force.unban');
        Route::put('brute-force/whitelist', [BruteForceController::class, 'updateWhitelist'])->middleware('throttle:20,1,admin-brute-force-whitelist')->name('brute-force.whitelist');
        Route::put('brute-force/crowdsec', [BruteForceController::class, 'updateCrowdSec'])->middleware('throttle:10,1,admin-crowdsec')->name('brute-force.crowdsec');
        Route::get('security-audit', [SecurityAuditController::class, 'index'])->middleware('throttle:60,1,admin-security-audit')->name('security-audit.index');
        Route::put('security-audit', [SecurityAuditController::class, 'update'])->middleware('throttle:10,1,admin-security-audit-update')->name('security-audit.update');
        Route::post('security-audit/run', [SecurityAuditController::class, 'run'])->middleware('throttle:10,1,admin-security-audit-update')->name('security-audit.run');
        Route::get('firewall', [FirewallController::class, 'index'])->middleware('throttle:60,1,admin-firewall')->name('firewall.index');
        Route::put('firewall', [FirewallController::class, 'apply'])->middleware('throttle:30,1,admin-firewall-apply')->name('firewall.apply');
        Route::post('firewall/confirm', [FirewallController::class, 'confirm'])->middleware('throttle:30,1,admin-firewall-confirm')->name('firewall.confirm');
        Route::post('firewall/cancel', [FirewallController::class, 'cancel'])->middleware('throttle:30,1,admin-firewall-cancel')->name('firewall.cancel');
        Route::get('processes', [ProcessController::class, 'index'])->middleware('throttle:60,1,admin-processes')->name('processes.index');
        Route::post('processes/kill', [ProcessController::class, 'kill'])->middleware('throttle:30,1,admin-process-kill')->name('processes.kill');
        Route::get('dns', [AdminDnsController::class, 'index'])->name('dns.index');
        Route::get('dns/zones/{dnsZone}', [AdminDnsController::class, 'show'])->name('dns.zones.show');
        Route::post('dns/zones/{dnsZone}/records', [DnsController::class, 'store'])->name('dns.records.store');
        Route::put('dns/records/{dnsRecord}', [DnsController::class, 'update'])->name('dns.records.update');
        Route::delete('dns/records/{dnsRecord}', [DnsController::class, 'destroy'])->name('dns.records.destroy');
        Route::post('dns/zones/{dnsZone}/reset', [DnsController::class, 'reset'])->name('dns.reset');
        Route::post('dns/zones/{dnsZone}/dnssec', [DnssecController::class, 'store'])->middleware('throttle:20,1,dnssec')->name('dns.dnssec.store');
        Route::delete('dns/zones/{dnsZone}/dnssec', [DnssecController::class, 'destroy'])->middleware('throttle:20,1,dnssec')->name('dns.dnssec.destroy');
        Route::get('dns/zones/{dnsZone}/propagation', [DnsPropagationController::class, 'zone'])->middleware('throttle:20,1,dns-propagation')->name('dns.propagation.zone');
        Route::get('dns/records/{dnsRecord}/propagation', [DnsPropagationController::class, 'record'])->middleware('throttle:20,1,dns-propagation')->name('dns.propagation.record');
        Route::post('dns/template', [AdminDnsController::class, 'storeTemplate'])->name('dns.template.store');
        Route::post('dns/template/reset', [AdminDnsController::class, 'resetTemplate'])->name('dns.template.reset');
        Route::put('dns/template/{dnsTemplateRecord}', [AdminDnsController::class, 'updateTemplate'])->name('dns.template.update');
        Route::delete('dns/template/{dnsTemplateRecord}', [AdminDnsController::class, 'destroyTemplate'])->name('dns.template.destroy');
        Route::get('dns-cluster', [DnsClusterController::class, 'index'])->middleware('throttle:60,1,admin-dns-cluster')->name('dns-cluster.index');
        Route::post('dns-cluster/nodes', [DnsClusterController::class, 'store'])->middleware('throttle:10,1,admin-dns-cluster-join')->name('dns-cluster.nodes.store');
        Route::post('dns-cluster/retry', [DnsClusterController::class, 'retry'])->middleware('throttle:10,1,admin-dns-cluster-retry')->name('dns-cluster.retry');
        Route::delete('dns-cluster/nodes/{dnsNode}', [DnsClusterController::class, 'destroy'])->name('dns-cluster.nodes.destroy');

        // The panel of a DNS server; a hosting server does not have these.
        Route::prefix('dns-server')->name('dns-server.')->group(function () {
            Route::get('servers', [DnsServerServerController::class, 'index'])->name('servers.index');
            Route::post('servers', [DnsServerServerController::class, 'store'])->middleware('throttle:20,1,dns-server-change')->name('servers.store');
            Route::put('servers/{dnsSource}', [DnsServerServerController::class, 'update'])->middleware('throttle:20,1,dns-server-change')->name('servers.update');
            Route::post('servers/{dnsSource}/code', [DnsServerServerController::class, 'code'])->middleware('throttle:20,1,dns-server-code')->name('servers.code');
            Route::post('servers/{dnsSource}/renew', [DnsServerServerController::class, 'renew'])->middleware('throttle:20,1,dns-server-change')->name('servers.renew');
            Route::delete('servers/{dnsSource}', [DnsServerServerController::class, 'destroy'])->middleware('throttle:20,1,dns-server-change')->name('servers.destroy');
            Route::get('check', [DnsServerDomainController::class, 'check'])->middleware('throttle:30,1,dns-server-check')->name('check');
            Route::get('domains', [DnsServerDomainController::class, 'index'])->middleware('throttle:60,1,dns-server-domains')->name('domains.index');
            Route::get('domains/{domain}', [DnsServerDomainController::class, 'show'])->where('domain', '[a-z0-9.-]{3,253}')->middleware('throttle:60,1,dns-server-domains')->name('domains.show');
            Route::post('domains/{domain}/claim', [DnsServerDomainController::class, 'claim'])->where('domain', '[a-z0-9.-]{3,253}')->middleware('throttle:20,1,dns-server-change')->name('domains.claim');
            Route::put('info-page', DnsServerInfoPageController::class)->middleware('throttle:20,1,dns-server-change')->name('info-page');
        });
        Route::get('mail-queue', [MailQueueController::class, 'index'])->name('mail-queue.index');
        Route::post('mail-queue/retry', [MailQueueController::class, 'retry'])
            ->middleware('throttle:30,1,mail-queue')
            ->name('mail-queue.retry');
        Route::delete('mail-queue', [MailQueueController::class, 'destroy'])
            ->middleware('throttle:30,1,mail-queue')
            ->name('mail-queue.destroy');
        Route::get('server-settings', [ServerSettingController::class, 'index'])->name('server-settings.index');
        Route::get('antivirus', [AntivirusController::class, 'index'])->name('antivirus.index');
        Route::get('software', [SoftwareController::class, 'index'])->name('software.index');
        Route::post('software/php', [SoftwareController::class, 'installPhp'])
            ->middleware('throttle:10,1,software-php')
            ->name('software.php.install');
        Route::post('software/php/update', [SoftwareController::class, 'updatePhp'])
            ->middleware('throttle:10,1,software-php')
            ->name('software.php.update');
        Route::post('software/php/check', [SoftwareController::class, 'checkPhp'])
            ->middleware('throttle:10,1,software-php')
            ->name('software.php.check');
        Route::delete('software/php/{version}', [SoftwareController::class, 'removePhp'])
            ->where('version', '[0-9]\.[0-9]')
            ->middleware('throttle:10,1,software-php')
            ->name('software.php.remove');
        Route::put('software/php/{version}/extensions', [SoftwareController::class, 'updateExtensions'])
            ->where('version', '[0-9]\.[0-9]')
            ->middleware('throttle:10,1,software-php')
            ->name('software.php.extensions');
        Route::put('software/ioncube', [SoftwareController::class, 'updateIonCube'])
            ->middleware('throttle:5,1,software-ioncube')
            ->name('software.ioncube');
        Route::put('server-settings/hostname', [ServerSettingController::class, 'updateHostname'])
            ->middleware('throttle:5,1,server-hostname')
            ->name('server-settings.hostname');
        Route::post('server-settings/port', [ServerSettingController::class, 'tryPort'])
            ->middleware('throttle:5,1,server-port')
            ->name('server-settings.port');
        Route::post('server-settings/port/confirm', [ServerSettingController::class, 'confirmPort'])
            ->middleware('throttle:5,1,server-port-confirm')
            ->name('server-settings.port.confirm');
        Route::delete('server-settings/port', [ServerSettingController::class, 'cancelPort'])
            ->middleware('throttle:10,1,server-port-cancel')
            ->name('server-settings.port.cancel');
        Route::put('server-settings/timezone', [ServerSettingController::class, 'updateTimezone'])
            ->middleware('throttle:10,1,server-timezone')
            ->name('server-settings.timezone');
        Route::post('server-settings/hostname-certificate', [ServerSettingController::class, 'issueHostnameCertificate'])
            ->middleware('throttle:5,1,server-certificate')
            ->name('server-settings.hostname-certificate');
        Route::put('server-settings/telegram', [ServerSettingController::class, 'updateTelegram'])
            ->middleware('throttle:10,1,server-telegram')
            ->name('server-settings.telegram');
        Route::delete('server-settings/telegram', [ServerSettingController::class, 'destroyTelegram'])
            ->name('server-settings.telegram.destroy');
        Route::put('server-settings/database-remote-access', [ServerSettingController::class, 'updateDatabaseRemoteAccess'])
            ->middleware('throttle:5,1,server-database-remote')
            ->name('server-settings.database-remote-access');
        Route::put('antivirus/clamav', [AntivirusController::class, 'update'])
            ->middleware('throttle:5,1,antivirus-clamav')
            ->name('antivirus.clamav');
        Route::post('antivirus/scan', [AntivirusController::class, 'scan'])
            ->middleware('throttle:10,1,antivirus-scan')
            ->name('antivirus.scan');
        Route::post('antivirus/quarantine/restore', [AntivirusController::class, 'restore'])
            ->middleware('throttle:30,1,antivirus-restore')
            ->name('antivirus.quarantine.restore');
        Route::post('antivirus/quarantine/delete', [AntivirusController::class, 'delete'])
            ->middleware('throttle:30,1,antivirus-delete')
            ->name('antivirus.quarantine.delete');
        Route::put('antivirus/malware', [AntivirusController::class, 'updateMalwareCheck'])
            ->middleware('throttle:10,1,antivirus-malware')
            ->name('antivirus.malware');
        Route::post('antivirus/malware/run', [AntivirusController::class, 'runMalwareCheck'])
            ->middleware('throttle:10,1,antivirus-malware')
            ->name('antivirus.malware.run');
        Route::post('antivirus/malware/quarantine', [AntivirusController::class, 'quarantineFinding'])
            ->middleware('throttle:60,1,antivirus-malware-finding')
            ->name('antivirus.malware.quarantine');
        Route::post('antivirus/malware/ignore', [AntivirusController::class, 'ignoreFinding'])
            ->middleware('throttle:60,1,antivirus-malware-finding')
            ->name('antivirus.malware.ignore');
        Route::put('server-settings/waf', [ServerSettingController::class, 'updateWaf'])
            ->middleware('throttle:10,1,server-waf')
            ->name('server-settings.waf');
        Route::put('server-settings/locale', [ServerSettingController::class, 'updateLocale'])
            ->middleware('throttle:10,1,server-locale')
            ->name('server-settings.locale');
        Route::put('server-settings/custom-smtp', [ServerSettingController::class, 'updateCustomSmtp'])
            ->middleware('throttle:10,1,server-custom-smtp')
            ->name('server-settings.custom-smtp');
        Route::post('server-settings/custom-smtp/test', [ServerSettingController::class, 'testCustomSmtp'])
            ->middleware('throttle:5,1,server-custom-smtp-test')
            ->name('server-settings.custom-smtp.test');
        Route::post('server-settings/update', [ServerSettingController::class, 'startUpdate'])
            ->middleware('throttle:10,1,server-update')
            ->name('server-settings.update');
        Route::post('server-settings/update-check', [ServerSettingController::class, 'checkUpdate'])
            ->middleware('throttle:6,1,server-update-check')
            ->name('server-settings.update-check');
        Route::put('server-settings/update-channel', [ServerSettingController::class, 'setUpdateChannel'])
            ->middleware('throttle:10,1,server-update-channel')
            ->name('server-settings.update-channel');
        Route::put('server-settings/php-uploads', [ServerSettingController::class, 'updatePhpUploads'])
            ->middleware('throttle:10,1,server-uploads')
            ->name('server-settings.php-uploads');
        Route::put('server-settings/bandwidth', [ServerSettingController::class, 'updateBandwidth'])
            ->middleware('throttle:10,1,server-bandwidth')
            ->name('server-settings.bandwidth');
        Route::put('server-settings/mail-limits', [ServerSettingController::class, 'updateMailSendLimits'])
            ->middleware('throttle:10,1,server-mail-limits')
            ->name('server-settings.mail-limits');
        Route::put('server-settings/security-policy', [ServerSettingController::class, 'updateSecurityPolicy'])
            ->middleware('throttle:10,1,server-security-policy')
            ->name('server-settings.security-policy');
        Route::put('server-settings/nameservers', [ServerSettingController::class, 'updateNameservers'])
            ->middleware('throttle:10,1,server-nameservers')
            ->name('server-settings.nameservers');
        Route::post('services/rebuild', [ServiceController::class, 'rebuild'])
            ->middleware('throttle:6,1')
            ->name('services.rebuild');
        Route::post('services/drift/scan', [ServiceController::class, 'scan'])
            ->middleware('throttle:6,1,drift-scan')
            ->name('services.drift.scan');
        Route::post('services/drift/{configDrift}/rewrite', [ServiceController::class, 'rewrite'])
            ->middleware('throttle:30,1,drift-rewrite')
            ->name('services.drift.rewrite');
        Route::post('services/{unit}/{action}', [ServiceController::class, 'act'])
            ->where('unit', '[a-z0-9][a-z0-9@._-]{0,99}\.service')
            ->whereIn('action', ['start', 'stop', 'restart', 'reload'])
            ->middleware('throttle:30,1')
            ->name('services.act');
    });
});

require __DIR__.'/settings.php';
