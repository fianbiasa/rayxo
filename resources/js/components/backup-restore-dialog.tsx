import { router } from '@inertiajs/react';
import { RotateCcw } from 'lucide-react';
import type { ReactNode } from 'react';
import { useState } from 'react';
import InputError from '@/components/input-error';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import {
    Dialog,
    DialogClose,
    DialogContent,
    DialogDescription,
    DialogFooter,
    DialogHeader,
    DialogTitle,
} from '@/components/ui/dialog';
import { Label } from '@/components/ui/label';
import { Skeleton } from '@/components/ui/skeleton';
import { Spinner } from '@/components/ui/spinner';
import { formatDateTime } from '@/lib/format';
import { t, tc } from '@/lib/i18n';

/** What a backup holds, as the panel read it, or why it could not. */
export type InspectedBackup =
    | {
          name: string;
          created_at: string | null;
          files: boolean;
          email: boolean;
          databases: string[];
          postgres_databases: string[];
          mailboxes: string[];
          error?: undefined;
      }
    | { name: string; error: string };

/** One labelled checkbox. */
export function BackupChoice({
    id,
    checked,
    onChange,
    label,
    hint,
    disabled = false,
}: {
    id: string;
    checked: boolean;
    onChange: (checked: boolean) => void;
    label: string;
    hint?: string;
    disabled?: boolean;
}) {
    return (
        <div className="flex items-start gap-3">
            <Checkbox
                id={id}
                checked={checked}
                disabled={disabled}
                onCheckedChange={(value) => onChange(value === true)}
            />
            <div className="grid gap-0.5">
                <Label htmlFor={id} className="font-medium">
                    {label}
                </Label>
                {hint && (
                    <p className="text-xs text-muted-foreground">{hint}</p>
                )}
            </div>
        </div>
    );
}

/** Choose what of a backup goes back into the account. */
export function BackupRestoreDialog({
    name,
    inspected,
    action,
    onClose,
    children,
}: {
    name: string | null;
    inspected: InspectedBackup | null;
    /** Where the choice is posted. */
    action: string | null;
    onClose: () => void;
    /** Shown above the choices, e.g. which account the backup goes into. */
    children?: ReactNode;
}) {
    const [choice, setChoice] = useState<{
        for: string | null;
        files: boolean;
        email: boolean;
        databases: string[];
        postgresDatabases: string[];
    }>({
        for: null,
        files: false,
        email: false,
        databases: [],
        postgresDatabases: [],
    });
    const [processing, setProcessing] = useState(false);
    const [errors, setErrors] = useState<Record<string, string>>({});
    const backup = inspected && 'files' in inspected ? inspected : null;

    // A newly read backup starts with all it holds chosen.
    if (backup && choice.for !== backup.name) {
        setChoice({
            for: backup.name,
            files: backup.files,
            email: backup.email,
            databases: backup.databases,
            postgresDatabases: backup.postgres_databases,
        });
    }

    // Tick or untick one database of a list.
    const toggle = (list: string[], name: string, checked: boolean) =>
        checked ? [...list, name] : list.filter((other) => other !== name);

    const submit = () => {
        if (!backup || !action) {
            return;
        }

        setProcessing(true);
        router.post(
            action,
            {
                files: choice.files,
                email: choice.email,
                databases: choice.databases,
                postgres_databases: choice.postgresDatabases,
            },
            {
                preserveScroll: true,
                onSuccess: () => onClose(),
                onError: (failed) => setErrors(failed),
                onFinish: () => setProcessing(false),
            },
        );
    };

    return (
        <Dialog
            open={name !== null}
            onOpenChange={(open) => !open && onClose()}
        >
            <DialogContent className="rounded-2xl sm:max-w-lg">
                <DialogHeader>
                    <DialogTitle>{t('Restore backup')}</DialogTitle>
                    <DialogDescription className="font-mono text-xs">
                        {name}
                    </DialogDescription>
                </DialogHeader>

                {inspected === null ? (
                    <div className="grid gap-3">
                        <Skeleton className="h-5 w-2/3" />
                        <Skeleton className="h-5 w-1/2" />
                        <Skeleton className="h-5 w-3/5" />
                    </div>
                ) : !backup ? (
                    <p className="text-sm text-destructive">
                        {inspected.error}
                    </p>
                ) : (
                    backup && (
                        <div className="grid gap-4">
                            {children}
                            {backup.created_at && (
                                <p className="text-sm text-muted-foreground">
                                    {t('Created :time.', {
                                        time: formatDateTime(backup.created_at),
                                    })}
                                </p>
                            )}
                            {backup.files && (
                                <BackupChoice
                                    id="restore-files"
                                    checked={choice.files}
                                    onChange={(files) =>
                                        setChoice({ ...choice, files })
                                    }
                                    label={t('Website and home files')}
                                    hint={t(
                                        'Files in the backup replace their current versions; files created after the backup stay.',
                                    )}
                                />
                            )}
                            {backup.email && (
                                <BackupChoice
                                    id="restore-email"
                                    checked={choice.email}
                                    onChange={(email) =>
                                        setChoice({ ...choice, email })
                                    }
                                    label={t('Email')}
                                    hint={tc(
                                        ':count email account. Deleted email accounts are created again with their old passwords; existing email stays.|:count email accounts. Deleted email accounts are created again with their old passwords; existing email stays.',
                                        backup.mailboxes.length,
                                    )}
                                />
                            )}
                            {backup.databases.map((database) => (
                                <BackupChoice
                                    key={database}
                                    id={`restore-${database}`}
                                    checked={choice.databases.includes(
                                        database,
                                    )}
                                    onChange={(checked) =>
                                        setChoice({
                                            ...choice,
                                            databases: toggle(
                                                choice.databases,
                                                database,
                                                checked,
                                            ),
                                        })
                                    }
                                    label={t('Database :name', {
                                        name: database,
                                    })}
                                    hint={t(
                                        "Its contents are replaced with the backup's. If the database or its users were deleted, they are created again.",
                                    )}
                                />
                            ))}
                            {backup.postgres_databases.map((database) => (
                                <BackupChoice
                                    key={`pg-${database}`}
                                    id={`restore-pg-${database}`}
                                    checked={choice.postgresDatabases.includes(
                                        database,
                                    )}
                                    onChange={(checked) =>
                                        setChoice({
                                            ...choice,
                                            postgresDatabases: toggle(
                                                choice.postgresDatabases,
                                                database,
                                                checked,
                                            ),
                                        })
                                    }
                                    label={t('PostgreSQL database :name', {
                                        name: database,
                                    })}
                                    hint={t(
                                        "Its contents are replaced with the backup's. If the database was deleted, it is created again with its roles and their old passwords.",
                                    )}
                                />
                            ))}
                            <InputError
                                message={
                                    errors.backup ??
                                    errors.items ??
                                    errors.databases ??
                                    errors.postgres_databases ??
                                    errors.name
                                }
                            />
                        </div>
                    )
                )}

                <DialogFooter className="gap-2">
                    <DialogClose asChild>
                        <Button variant="outline">{t('Cancel')}</Button>
                    </DialogClose>
                    <Button onClick={submit} disabled={!backup || processing}>
                        {processing ? <Spinner /> : <RotateCcw />}
                        {t('Restore')}
                    </Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}
