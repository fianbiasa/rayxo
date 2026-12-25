import { Form } from '@inertiajs/react';
import type { ComponentProps, ReactNode } from 'react';
import { useState } from 'react';
import InputError from '@/components/input-error';
import { Button } from '@/components/ui/button';
import {
    Dialog,
    DialogClose,
    DialogContent,
    DialogDescription,
    DialogFooter,
    DialogHeader,
    DialogTitle,
    DialogTrigger,
} from '@/components/ui/dialog';
import { Spinner } from '@/components/ui/spinner';
import { t } from '@/lib/i18n';

type ConfirmFormProps = {
    form: Pick<ComponentProps<typeof Form>, 'action' | 'method'>;
    title: string;
    description: string;
    confirm: string;
    destructive?: boolean;
    onSuccess: () => void;
};

/**
 * What a dialog asks before something is deleted or turned off, and the
 * reason when the server refuses it.
 */
export function ConfirmForm({
    form,
    title,
    description,
    confirm,
    destructive = true,
    onSuccess,
}: ConfirmFormProps) {
    return (
        <Form
            {...form}
            options={{ preserveScroll: true }}
            onSuccess={onSuccess}
            className="grid gap-5"
        >
            {({ processing, errors }) => (
                <>
                    <DialogHeader>
                        <DialogTitle>{title}</DialogTitle>
                        <DialogDescription>{description}</DialogDescription>
                    </DialogHeader>
                    <InputError message={Object.values(errors)[0]} />
                    <DialogFooter className="gap-2">
                        <DialogClose asChild>
                            <Button type="button" variant="secondary">
                                {t('Cancel')}
                            </Button>
                        </DialogClose>
                        <Button
                            type="submit"
                            variant={destructive ? 'destructive' : 'default'}
                            disabled={processing}
                        >
                            {processing && <Spinner />}
                            {confirm}
                        </Button>
                    </DialogFooter>
                </>
            )}
        </Form>
    );
}

/** A button that only does its work once a dialog has been confirmed. */
export function ConfirmButton({
    children,
    variant,
    size,
    disabled,
    ...confirmation
}: Omit<ConfirmFormProps, 'onSuccess'> &
    Pick<ComponentProps<typeof Button>, 'variant' | 'size' | 'disabled'> & {
        children: ReactNode;
    }) {
    const [open, setOpen] = useState(false);

    return (
        <Dialog open={open} onOpenChange={setOpen}>
            <DialogTrigger asChild>
                <Button
                    type="button"
                    variant={variant}
                    size={size}
                    disabled={disabled}
                >
                    {children}
                </Button>
            </DialogTrigger>
            <DialogContent className="rounded-2xl">
                <ConfirmForm
                    {...confirmation}
                    onSuccess={() => setOpen(false)}
                />
            </DialogContent>
        </Dialog>
    );
}
