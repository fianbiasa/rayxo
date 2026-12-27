import type { TranslationKey } from '@/lib/i18n';
import { intlLocale, t, tc, tk } from '@/lib/i18n';
import type { QuotaKey, Role } from '@/types';

/** Display names of the account roles. */
export const roleLabels: Record<Role, TranslationKey> = {
    admin: tk('Administrator'),
    reseller: tk('Reseller'),
    user: tk('User'),
};

export function roleLabel(role: Role): string {
    return t(roleLabels[role]);
}

/** What an audit log entry records, by its action name. */
export const auditActionLabels: Record<string, TranslationKey> = {
    'account.created': tk('Account created'),
    'account.deleted': tk('Account deleted'),
    'account.transferred': tk('Account moved to another owner'),
    'account.reseller_package_changed': tk('Reseller package switched'),
    'account.login_as': tk('Signed in as this account'),
    'account.login_as_ended': tk('Returned from signing in as this account'),
    'account.suspended': tk('Account suspended'),
    'account.unsuspended': tk('Account unsuspended'),
    'account.password_reset': tk('Password reset'),
    'account.package_changed': tk('Account package changed'),
    'account.addresses_changed': tk('Account IP addresses changed'),
    'auth.login': tk('Signed in to the panel'),
    'auth.failed': tk('Failed sign-in to the panel'),
    'domain.created': tk('Domain added'),
    'domain.deleted': tk('Domain deleted'),
    'domain.ssl_requested': tk('SSL requested'),
    'domain.ssl_fell_back': tk('Wildcard SSL fell back to standard'),
    'domain.ssl_missing': tk(
        'SSL certificate missing, website served over HTTP',
    ),
    'domain.ssl_removed': tk('SSL removed'),
    'domain.ssl_cancelled': tk('SSL request cancelled'),
    'domain.ssl_custom_installed': tk('Custom certificate installed'),
    'domain.https_forced': tk('Force HTTPS turned on'),
    'domain.https_unforced': tk('Force HTTPS turned off'),
    'domain.php_changed': tk('PHP version changed'),
    'domain.php_settings_changed': tk('PHP settings changed'),
    'subdomain.created': tk('Subdomain added'),
    'subdomain.deleted': tk('Subdomain deleted'),
    'pointer.created': tk('Pointer added'),
    'pointer.deleted': tk('Pointer deleted'),
    'database.created': tk('Database created'),
    'database.deleted': tk('Database deleted'),
    'database.phpmyadmin_opened': tk('phpMyAdmin opened'),
    'database_user.created': tk('Database user created'),
    'database_user.updated': tk('Database user changed'),
    'database_user.deleted': tk('Database user deleted'),
    'redis.enabled': tk('Redis turned on'),
    'redis.disabled': tk('Redis turned off'),
    'redis.password_rotated': tk('Redis password changed'),
    'nodeapp.enabled': tk('Node.js app turned on'),
    'nodeapp.disabled': tk('Node.js app turned off'),
    'nodeapp.env_changed': tk('Node.js app updated'),
    'nodeapp.restarted': tk('Node.js app restarted'),
    'pythonapp.enabled': tk('Python app turned on'),
    'pythonapp.disabled': tk('Python app turned off'),
    'pythonapp.updated': tk('Python app updated'),
    'pythonapp.restarted': tk('Python app restarted'),
    'pythonapp.packages_installed': tk('Python app packages installed'),
    'git.created': tk('Git repository added'),
    'git.updated': tk('Git repository changed'),
    'git.deleted': tk('Git repository removed'),
    'git.deployed': tk('Git repository deployed'),
    'git.webhook_renewed': tk('Git webhook renewed'),
    'git.key_replaced': tk('Git deploy key replaced'),
    'wordpress.installed': tk('WordPress installed'),
    'wordpress.updated': tk('WordPress site updated'),
    'wordpress.password_reset': tk('WordPress admin password changed'),
    'wordpress.maintenance_changed': tk('WordPress maintenance mode changed'),
    'wordpress.deleted': tk('WordPress site deleted'),
    'wordpress.staging_created': tk('WordPress staging copy made'),
    'wordpress.staging_pushed': tk('WordPress staging copy pushed to live'),
    'wordpress.auto_update_changed': tk('WordPress automatic updates changed'),
    'app.installed': tk('App installed'),
    'app.deleted': tk('App deleted'),
    'postgres.created': tk('PostgreSQL database created'),
    'postgres.deleted': tk('PostgreSQL database deleted'),
    'postgres.exported': tk('PostgreSQL database exported'),
    'postgres.imported': tk('PostgreSQL database import started'),
    'postgres_user.created': tk('PostgreSQL role created'),
    'postgres_user.updated': tk('PostgreSQL role changed'),
    'postgres_user.deleted': tk('PostgreSQL role deleted'),
    'postgres_user.password_rotated': tk('PostgreSQL role password changed'),
    'ftp_account.created': tk('FTP account created'),
    'ftp_account.updated': tk('FTP account changed'),
    'ftp_account.deleted': tk('FTP account deleted'),
    'file.created': tk('File created'),
    'file.folder_created': tk('Folder created'),
    'file.renamed': tk('File renamed'),
    'file.copied': tk('File copied'),
    'file.moved': tk('File moved'),
    'file.trashed': tk('File moved to Trash'),
    'file.restored': tk('File restored from Trash'),
    'file.purged': tk('File deleted permanently'),
    'file.permissions_changed': tk('File permissions changed'),
    'file.uploaded': tk('File uploaded'),
    'file.saved': tk('File saved in the editor'),
    'file.compressed': tk('Archive created'),
    'service.start': tk('Service started'),
    'service.stop': tk('Service stopped'),
    'service.restart': tk('Service restarted'),
    'service.reload': tk('Service reloaded'),
    'server.rebuilt': tk('Server configuration rewritten'),
    'server.drift_scanned': tk('Config drift check run'),
    'server.drift_rewritten': tk('Config drift rewritten'),
    'domain.www_changed': tk('www address changed'),
    'domain.php_enabled': tk('PHP turned on'),
    'domain.php_disabled': tk('PHP turned off'),
    'domain.root_changed': tk('Website folder changed'),
    'server.timezone_changed': tk('Server timezone changed'),
    'server.nameservers_changed': tk('DNS nameservers changed'),
    'dns.record_created': tk('DNS record added'),
    'dns.record_updated': tk('DNS record changed'),
    'dns.record_deleted': tk('DNS record deleted'),
    'dns.zone_reset': tk('DNS zone reset to default'),
    'dns.dnssec_enabled': tk('DNSSEC turned on'),
    'dns.dnssec_disabled': tk('DNSSEC turned off'),
    'dns.template_changed': tk('DNS template changed'),
    'dns.template_reset': tk('DNS template reset to default'),
    'dns.template_copied': tk('Own DNS template created'),
    'dns.cluster_joined': tk('DNS server connected'),
    'dns.cluster_left': tk('DNS server removed'),
    'dns.source_added': tk('Hosting server added'),
    'dns.source_moved': tk('Hosting server address changed'),
    'dns.source_code_shown': tk('Join code shown'),
    'dns.source_code_renewed': tk('New join code made'),
    'dns.source_removed': tk('Hosting server removed'),
    'dns.info_page_changed': tk('Information page changed'),
    'dns.zone_claimed': tk('Domain taken from another server'),
    'mail_domain.enabled': tk('Domain email turned on'),
    'mail_domain.mode_updated': tk('Domain mail receiver changed'),
    'mailbox.created': tk('Email account created'),
    'mailbox.updated': tk('Email account changed'),
    'mailbox.deleted': tk('Email account deleted'),
    'mailbox.webmail_opened': tk('Webmail opened'),
    'mailbox.suspended': tk('Email account sign-in turned off'),
    'mailbox.unsuspended': tk('Email account sign-in turned on'),
    'mailbox.send_limit_changed': tk('Email account send limit changed'),
    'mailbox.spam_settings_updated': tk('Email account spam filter changed'),
    'mail_forwarder.created': tk('Email forwarder created'),
    'mail_forwarder.updated': tk('Email forwarder changed'),
    'mail_forwarder.deleted': tk('Email forwarder deleted'),
    'mail_domain.catchall_updated': tk('Catch-all changed'),
    'mailbox.autoreply_updated': tk('Auto-reply changed'),
    'mailbox.filter_created': tk('Email filter created'),
    'mailbox.filter_deleted': tk('Email filter deleted'),
    'server.ioncube_changed': tk('ionCube Loader changed'),
    'server.php_install_started': tk('PHP version installation started'),
    'server.php_remove_started': tk('PHP version removal started'),
    'server.php_update_started': tk('PHP update started'),
    'server.php_extensions_started': tk('PHP extension change started'),
    'server.clamav_changed': tk('ClamAV changed'),
    'server.waf_changed': tk('ModSecurity (WAF) changed'),
    'server.custom_smtp_changed': tk('Custom SMTP changed'),
    'server.clamav_scanned': tk('ClamAV scan run'),
    'server.virus_restored': tk('File restored from quarantine'),
    'server.virus_deleted': tk('File deleted from quarantine'),
    'server.crowdsec_enabled': tk('CrowdSec turned on'),
    'server.crowdsec_disabled': tk('CrowdSec turned off'),
    'server.malware_check_enabled': tk('Malware check turned on'),
    'server.malware_check_disabled': tk('Malware check turned off'),
    'server.malware_check_started': tk('Malware check started'),
    'server.malware_quarantined': tk('Malware moved to quarantine'),
    'server.malware_marked_safe': tk('File marked as safe'),
    'server.security_audit_enabled': tk('Weekly security audit turned on'),
    'server.security_audit_disabled': tk('Weekly security audit turned off'),
    'server.security_audit_started': tk('Security audit started'),
    'server.php_uploads_changed': tk('PHP upload limit changed'),
    'server.hostname_ssl_requested': tk('Hostname SSL requested'),
    'server.hostname_change_started': tk('Hostname change started'),
    'server.panel_port_tried': tk('Panel port tried'),
    'server.panel_port_changed': tk('Panel port changed'),
    'server.panel_port_cancelled': tk('Panel port trial cancelled'),
    'server.mail_send_limits_changed': tk('Server email send limits changed'),
    'server.security_policy_changed': tk('Security policy changed'),
    'server.locale_changed': tk('Default language changed'),
    'server.update_started': tk('Panel update started'),
    'server.update_channel_changed': tk('Update channel changed'),
    'bfm.unbanned': tk('IP unblocked from brute-force protection'),
    'bfm.whitelist_changed': tk('Brute-force whitelist changed'),
    'firewall.applied': tk('Firewall applied'),
    'firewall.confirmed': tk('Firewall change confirmed'),
    'firewall.cancelled': tk('Firewall change cancelled'),
    'system.file_changed': tk('Configuration file changed'),
    'system.file_restored': tk('Configuration file restored'),
    'mail.queue_retried': tk('Queued email resent'),
    'mail.queue_deleted': tk('Queued email deleted'),
    'ip.added': tk('IP address added'),
    'ip.updated': tk('IP address changed'),
    'ip.assigned': tk('IP address owner changed'),
    'ip.removed': tk('IP address removed'),
    'reseller.branding_updated': tk('Branding changed'),
    'reseller.nameservers_updated': tk('Reseller nameservers changed'),
    'reseller.login_domain_changed': tk('Login domain changed'),
    'file.extracted': tk('Archive extracted'),
    'cron_job.created': tk('Cron job created'),
    'backup.created': tk('Backup created'),
    'backup.restored': tk('Backup restored'),
    'backup.deleted': tk('Backup deleted'),
    'backup.schedule_changed': tk('Automatic backup settings changed'),
    'backup.run_started': tk('Backup of all accounts started'),
    'backup.server_restored': tk('Server backup restored'),
    'backup.server_downloaded': tk('Server backup downloaded'),
    'backup.server_deleted': tk('Server backup deleted'),
    'backup.server_created': tk('Server backup created'),
    'backup.account_restored': tk('Account recreated from a backup'),
    'backup.system_settings_changed': tk('System backup settings changed'),
    'backup.system_created': tk('System backup created'),
    'backup.system_downloaded': tk('System backup downloaded'),
    'backup.system_deleted': tk('System backup deleted'),
    'backup.server_scanned': tk('Backups in the server folder registered'),
    'backup.remote_changed': tk('Remote backup destination changed'),
    'backup.remote_fetched': tk('Backup fetched from the remote destination'),
    'account.login_link_created': tk('One-time login link created'),
    'account.password_changed': tk('Account password changed'),
    'backup.import_started': tk('Account import started'),
    'backup.imported': tk('Account imported from another panel'),
    'backup.transfer_started': tk(
        'Account transfer from another server started',
    ),
    'cron_job.updated': tk('Cron job changed'),
    'cron_job.deleted': tk('Cron job deleted'),
    'cron_job.email_changed': tk('Cron output email changed'),
    'worker.created': tk('Background process added'),
    'worker.updated': tk('Background process changed'),
    'worker.paused': tk('Background process paused'),
    'worker.resumed': tk('Background process resumed'),
    'worker.restarted': tk('Background process restarted'),
    'worker.deleted': tk('Background process deleted'),
    'account.sftp_password_set': tk('SFTP password set'),
    'account.sftp_password_removed': tk('SFTP password removed'),
    'account.ssh_enabled': tk('SSH turned on'),
    'account.ssh_disabled': tk('SSH turned off'),
    'terminal.opened': tk('Web terminal opened'),
    'ssh_key.added': tk('SSH key added'),
    'ssh_key.removed': tk('SSH key removed'),
    'redirect.created': tk('Redirect added'),
    'redirect.deleted': tk('Redirect deleted'),
    'database.remote_host_added': tk('Remote database host allowed'),
    'database.remote_host_removed': tk('Remote database host removed'),
    'database.exported': tk('Database exported'),
    'domain.log_downloaded': tk('Website log downloaded'),
    'server.process_killed': tk('Process stopped'),
    'login_key.created': tk('Login key created'),
    'login_key.deleted': tk('Login key deleted'),
    'notification.channel_saved': tk('Notification settings saved'),
    'notification.channel_removed': tk('Notification channel removed'),
    'notification.channel_verified': tk('Notification target verified'),
    'server.telegram_bot_set': tk('Telegram bot set up'),
    'server.telegram_bot_removed': tk('Telegram bot removed'),
    'ticket.opened': tk('Ticket opened'),
    'ticket.closed': tk('Ticket closed'),
    'ticket.reopened': tk('Ticket reopened'),
    'announcement.sent': tk('Mass message sent'),
    'database.imported': tk('Database import started'),
    'database.maintained': tk('Database tables checked'),
    'server.database_remote_access_changed': tk(
        'Remote database access changed',
    ),
    'domain.limits_changed': tk('Website limits changed'),
    'domain.limit_reached': tk('Website stopped at its limit'),
    'domain.limit_cleared': tk('Website running again under its limit'),
    'domain.cgi_enabled': tk('CGI turned on'),
    'domain.cgi_disabled': tk('CGI turned off'),
    'domain.proc_open_enabled': tk('proc_open turned on'),
    'domain.proc_open_disabled': tk('proc_open turned off'),
    'domain.modsecurity_changed': tk('ModSecurity (WAF) changed'),
    'domain.csr_created': tk('CSR created'),
    'domain.csr_deleted': tk('CSR deleted'),
    'domain.error_page_saved': tk('Error page saved'),
    'domain.error_page_removed': tk('Error page reset to default'),
    'protected_directory.created': tk('Folder protected with a password'),
    'protected_directory.deleted': tk('Folder protection removed'),
    'protected_directory.login_added': tk('Folder login added'),
    'protected_directory.login_password_changed': tk(
        'Folder login password changed',
    ),
    'protected_directory.login_removed': tk('Folder login removed'),
    'domain.hotlink_changed': tk('Hotlink protection changed'),
    'domain.mime_types_changed': tk('MIME types changed'),
    'domain.nginx_headers_changed': tk('Response headers changed'),
    'domain.routes_changed': tk('Paths to other websites changed'),
    'domain.static_folders_changed': tk('Static folders changed'),
    'domain.app_limits_changed': tk('App limits changed'),
    'domain.config_changed': tk('Website configuration changed'),
    'domain.php_extensions_changed': tk('PHP extensions changed'),
    'package.created': tk('Package created'),
    'package.updated': tk('Package changed'),
    'package.deleted': tk('Package deleted'),
    'reseller_package.created': tk('Reseller package created'),
    'reseller_package.updated': tk('Reseller package changed'),
    'reseller_package.deleted': tk('Reseller package deleted'),
    'server.bandwidth_suspend_changed': tk(
        'Automatic suspension over bandwidth changed',
    ),
};

/** An audit log action in words, or its raw name when it has no label. */
export function auditActionLabel(action: string): string {
    const label: TranslationKey | undefined = auditActionLabels[action];

    return label === undefined ? action : t(label);
}

/** The quantities a package limits, in the order the panel shows them. */
export const quotaKeys: QuotaKey[] = [
    'disk_mb',
    'inodes',
    'bandwidth_mb',
    'domains',
    'subdomains',
    'pointers',
    'email_accounts',
    'email_forwarders',
    'databases',
    'ftp_accounts',
    'cron_jobs',
    'workers',
];

/** Display names of the quantities a package limits. */
export const quotaLabels: Record<QuotaKey, TranslationKey> = {
    disk_mb: tk('Disk'),
    inodes: tk('Inodes'),
    bandwidth_mb: tk('Bandwidth'),
    domains: tk('Domains'),
    subdomains: tk('Subdomains'),
    pointers: tk('Pointers'),
    email_accounts: tk('Email accounts'),
    email_forwarders: tk('Email forwarders'),
    databases: tk('Databases'),
    ftp_accounts: tk('FTP accounts'),
    cron_jobs: tk('Cron jobs'),
    workers: tk('Background processes'),
};

export function quotaLabel(key: QuotaKey): string {
    return t(quotaLabels[key]);
}

/** "500 MB", "1 GB", "1.5 TB" (in English) */
export function formatMegabytes(megabytes: number): string {
    const units = ['MB', 'GB', 'TB'];
    let value = megabytes;
    let unit = 0;

    while (value >= 1024 && unit < units.length - 1) {
        value /= 1024;
        unit++;
    }

    return `${value.toLocaleString(intlLocale(), { maximumFractionDigits: 1 })} ${units[unit]}`;
}

/** "0 B", "512 KB", "12.3 MB", "1.2 GB" (in English) */
export function formatBytes(bytes: number): string {
    const units = ['B', 'KB', 'MB', 'GB', 'TB'];
    let value = bytes;
    let unit = 0;

    while (value >= 1024 && unit < units.length - 1) {
        value /= 1024;
        unit++;
    }

    return `${value.toLocaleString(intlLocale(), { maximumFractionDigits: unit < 2 ? 0 : 1 })} ${units[unit]}`;
}

/** Disk usage against its limit: "120 MB / 1 GB", "120 MB" or "—". */
export function formatDiskUsage(
    usedMb: number | null,
    limitMb: number | null,
): string {
    if (usedMb === null) {
        return '—';
    }

    return limitMb === null
        ? formatMegabytes(usedMb)
        : `${formatMegabytes(usedMb)} / ${formatMegabytes(limitMb)}`;
}

/** A package limit as people read it: "1 GB", "5" or "Unlimited". */
export function formatQuota(key: QuotaKey, value: number | null): string {
    if (value === null) {
        return t('Unlimited');
    }

    return key === 'disk_mb' || key === 'bandwidth_mb'
        ? formatMegabytes(value)
        : value.toLocaleString(intlLocale());
}

/** What a task asks the server agent to do, by its agent method. */
export const taskActionLabels: Record<string, TranslationKey> = {
    'account.create': tk('Create the account on the server'),
    'account.suspend': tk('Suspend the account'),
    'account.unsuspend': tk('Unsuspend the account'),
    'account.delete': tk('Delete the account from the server'),
    'account.set_quota': tk('Set the disk quota'),
    'web.apply_domain': tk("Set up the domain's website"),
    'web.remove_domain': tk("Remove the domain's website"),
    'php.remove_pool': tk('Delete the PHP pool'),
    'ssl.issue': tk('Install an SSL certificate'),
    'ssl.issue_hostname': tk('Install the hostname SSL'),
    'ssl.install': tk('Install your own certificate'),
    'db.create_database': tk('Create a database'),
    'backup.create': tk('Create a backup'),
    'backup.restore': tk('Restore a backup'),
    'backup.server_restore': tk('Restore a server backup'),
    'db.delete_database': tk('Delete a database'),
    'db.apply_user': tk('Set up a database user'),
    'db.delete_user': tk('Delete a database user'),
    'pg.create_database': tk('Create a PostgreSQL database'),
    'pg.delete_database': tk('Delete a PostgreSQL database'),
    'pg.apply_user': tk('Set up a PostgreSQL role'),
    'pg.delete_user': tk('Delete a PostgreSQL role'),
    'pg.import': tk('Import a PostgreSQL database'),
    'ftp.ensure_dir': tk('Prepare the FTP folder'),
    'cron.apply': tk('Apply cron jobs'),
    'account.set_password': tk('Set the SFTP password'),
    'account.set_ssh': tk('Set SSH access'),
    'account.ssh_keys': tk('Write SSH keys'),
    'ssl.delete': tk('Delete an SSL certificate'),
    'system.info': tk('Read server info'),
    'wordpress.install': tk('Install WordPress'),
    'wordpress.info': tk('Check a WordPress site'),
    'wordpress.update': tk('Update a WordPress site'),
    'wordpress.reset_password': tk('Change a WordPress admin password'),
    'wordpress.maintenance': tk('Change WordPress maintenance mode'),
    'wordpress.delete': tk('Delete a WordPress site'),
    'wordpress.scan': tk('Look for WordPress sites'),
    'wordpress.clone': tk('Make a WordPress staging copy'),
    'wordpress.push': tk('Push a WordPress staging copy to live'),
    'app.install': tk('Install an app'),
    'app.delete': tk('Delete an app'),
    'nodeapp.provision': tk('Start the Node.js app'),
    'nodeapp.restart': tk('Restart the Node.js app'),
    'nodeapp.deprovision': tk('Stop the Node.js app'),
    'nodeapp.check': tk('Check the Node.js app'),
    'pyapp.venv': tk("Install the Python app's packages"),
    'pyapp.provision': tk('Start the Python app'),
    'pyapp.restart': tk('Restart the Python app'),
    'pyapp.deprovision': tk('Stop the Python app'),
    'pyapp.check': tk('Check the Python app'),
    'worker.apply': tk('Start the background process'),
    'worker.restart': tk('Restart the background process'),
    'worker.remove': tk('Stop the background process'),
    'worker.check': tk('Check the background process'),
    'git.key': tk('Make a Git deploy key'),
    'git.deploy': tk('Deploy from Git'),
    'git.remove': tk('Remove a Git deploy key'),
};

/** A task's agent method in words, or the method when it has no label. */
export function taskActionLabel(action: string): string {
    const label: TranslationKey | undefined = taskActionLabels[action];

    return label === undefined ? action : t(label);
}

/** "Feb 5, 2027" (in English) */
export function formatDate(iso: string): string {
    return new Date(iso).toLocaleDateString(intlLocale(), {
        dateStyle: 'medium',
    });
}

export function formatDateTime(iso: string): string {
    return new Date(iso).toLocaleString(intlLocale(), {
        dateStyle: 'medium',
        timeStyle: 'short',
    });
}

/** "Feb 5, 14:03:27" (in English): lines of a log that follow each other by seconds. */
export function formatLogTime(iso: string): string {
    return new Date(iso).toLocaleString(intlLocale(), {
        day: 'numeric',
        month: 'short',
        hour: '2-digit',
        minute: '2-digit',
        second: '2-digit',
        hour12: false,
    });
}

/** "2 minutes ago", "yesterday", ... for times in the past. */
export function formatRelative(iso: string): string {
    const seconds = Math.round((new Date(iso).getTime() - Date.now()) / 1000);
    const format = new Intl.RelativeTimeFormat(intlLocale(), {
        numeric: 'auto',
    });
    const units: [Intl.RelativeTimeFormatUnit, number][] = [
        ['day', 86_400],
        ['hour', 3_600],
        ['minute', 60],
    ];

    for (const [unit, size] of units) {
        if (Math.abs(seconds) >= size) {
            return format.format(Math.round(seconds / size), unit);
        }
    }

    return t('just now');
}

/** "3 days 4 hours", "2 hours 5 minutes", "7 minutes" (in English) */
export function formatUptime(seconds: number): string {
    const days = Math.floor(seconds / 86_400);
    const hours = Math.floor((seconds % 86_400) / 3_600);
    const minutes = Math.floor((seconds % 3_600) / 60);

    if (days > 0) {
        return `${tc(':count day|:count days', days)} ${tc(':count hour|:count hours', hours)}`;
    }

    return hours > 0
        ? `${tc(':count hour|:count hours', hours)} ${tc(':count minute|:count minutes', minutes)}`
        : tc(':count minute|:count minutes', minutes);
}

/** CPU time from milliseconds: "45 seconds", "12.5 minutes", "3.2 hours". */
export function formatCpuTime(milliseconds: number): string {
    const seconds = milliseconds / 1000;
    const amount = (value: number): string =>
        value.toLocaleString(intlLocale(), { maximumFractionDigits: 1 });

    if (seconds >= 3_600) {
        return tc(':count hour|:count hours', seconds / 3_600, {
            count: amount(seconds / 3_600),
        });
    }

    if (seconds >= 60) {
        return tc(':count minute|:count minutes', seconds / 60, {
            count: amount(seconds / 60),
        });
    }

    return tc(':count second|:count seconds', seconds, {
        count: amount(seconds),
    });
}

export function percentage(used: number, total: number): number {
    return total > 0 ? Math.round((used / total) * 100) : 0;
}
