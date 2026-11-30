<?php

/*
 * English names for form fields whose name in the code reads badly in a
 * message ("bandwidth mb", "php version"). Laravel merges this over its own
 * English validation messages, so only the names are here.
 */

return [

    'attributes' => [
        'attachments.*' => 'attachment',
        'bandwidth_mb' => 'bandwidth quota',
        'body' => 'reply text',
        'catchall_target' => 'catch-all destination',
        'chunk' => 'upload part',
        'code' => 'authentication code',
        'credential' => 'passkey credential',
        'cron_email' => 'cron output email',
        'cron_jobs' => 'cron job limit',
        'databases' => 'database limit',
        'date_timezone' => 'timezone',
        'destination' => 'destination URL',
        'destinations' => 'destination addresses',
        'directory' => 'folder',
        'disk_mb' => 'disk quota',
        'domain_id' => 'domain',
        'domains' => 'domain limit',
        'email_accounts' => 'email account limit',
        'email_forwarders' => 'email forwarder limit',
        'ends_on' => 'end date',
        'field' => 'checked part',
        'ftp_accounts' => 'FTP account limit',
        'ids' => 'items',
        'inodes' => 'inode limit',
        'interval_days' => 'reply interval',
        'local_part' => 'address name',
        'max_execution_time' => 'maximum execution time',
        'max_input_time' => 'maximum input time',
        'max_input_vars' => 'maximum input variables',
        'ns1' => 'nameserver 1',
        'ns2' => 'nameserver 2',
        'operator' => 'match type',
        'package_id' => 'package',
        'paths' => 'files',
        'php_version' => 'PHP version',
        'pointers' => 'pointer limit',
        'post_max_size' => 'POST size limit',
        'quota_mb' => 'quota',
        'ssl' => 'SSL',
        'starts_on' => 'start date',
        'status_code' => 'redirect type',
        'subdomains' => 'subdomain limit',
        'target' => 'destination folder',
        'ttl' => 'TTL',
        'upload_max_filesize' => 'upload size limit',
        'value' => 'text',
        'wildcard' => 'subpath option',
    ],

];
