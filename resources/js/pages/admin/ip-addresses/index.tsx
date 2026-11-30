import { Form, Head } from '@inertiajs/react';
import { Network, Pencil, Plus, Trash2 } from 'lucide-react';
import { useState } from 'react';
import InputError from '@/components/input-error';
import { PageHeader } from '@/components/page-header';
import { Panel, tableStyles } from '@/components/panel';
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
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import {
    Select,
    SelectContent,
    SelectItem,
    SelectTrigger,
    SelectValue,
} from '@/components/ui/select';
import { Spinner } from '@/components/ui/spinner';
import { t, tc } from '@/lib/i18n';
import type { AccountScope } from '@/lib/scoped-routes';
import * as adminIpAddresses from '@/routes/admin/ip-addresses';
import * as resellerIpAddresses from '@/routes/reseller/ip-addresses';

type IpAddressRow = {
    id: number;
    address: string;
    version: 4 | 6;
    prefix: number;
    /** The reseller it was given to; null for the administrators'. */
    owner: { id: number; username: string } | null;
    dedicated: boolean;
    /** Whether RAYXO put it on the network interface. */
    added: boolean;
    note: string | null;
    /** The accounts whose websites are served on it. */
    accounts: string[];
};

type ServerAddress = {
    address: string;
    prefix: number;
    interface: string;
    added: boolean;
    primary: boolean;
};

type Reseller = { id: number; username: string };

/** The select's value for "the administrators"; Radix items cannot be empty. */
const administrators = 'admin';

/**
 * The server's extra IP addresses: administrators add them, give them to
 * resellers and remove them; the owner marks them dedicated or shared.
 * Accounts get them in the account list (Alamat IP).
 */
export default function IpAddressesIndex({
    scope,
    mainAddress,
    addresses,
    serverAddresses,
    resellers,
}: {
    scope: AccountScope;
    mainAddress: string | null;
    addresses: IpAddressRow[];
    serverAddresses?: ServerAddress[] | null;
    resellers: Reseller[];
}) {
    const isAdmin = scope === 'admin';
    const routes = isAdmin ? adminIpAddresses : resellerIpAddresses;
    const [editing, setEditing] = useState<IpAddressRow | null>(null);
    const [removing, setRemoving] = useState<IpAddressRow | null>(null);

    return (
        <>
            <Head title={t('IP addresses')} />

            <PageHeader
                title={t('IP addresses')}
                description={
                    isAdmin
                        ? mainAddress
                            ? t(
                                  "Extra server IP addresses for account websites. Accounts without their own address use the server's main address (:address).",
                                  { address: mainAddress },
                              )
                            : t(
                                  "Extra server IP addresses for account websites. Accounts without their own address use the server's main address.",
                              )
                        : t(
                              'The IP addresses the admin gave you. Give them to accounts through the IP addresses menu in the account list.',
                          )
                }
            />

            {isAdmin && (
                <Panel
                    title={t('Add address')}
                    description={t(
                        "Addresses that aren't on the server yet are added by RAYXO to the main network interface and put back after a reboot. Make sure your VPS provider already routes the address to this server.",
                    )}
                >
                    <Form
                        {...adminIpAddresses.store.form()}
                        options={{ preserveScroll: true }}
                        resetOnSuccess
                        className="grid gap-4 md:grid-cols-[2fr_1fr_2fr_auto] md:items-start"
                    >
                        {({ processing, errors }) => (
                            <>
                                <div className="grid gap-2">
                                    <Label htmlFor="address">
                                        {t('IP address')}
                                    </Label>
                                    <Input
                                        id="address"
                                        name="address"
                                        required
                                        autoComplete="off"
                                        maxLength={45}
                                        placeholder={t(
                                            'e.g. 203.0.113.10 or 2001:db8::10',
                                        )}
                                        className="font-mono"
                                    />
                                    <InputError message={errors.address} />
                                </div>
                                <div className="grid gap-2">
                                    <Label htmlFor="prefix">
                                        {t('Prefix (optional)')}
                                    </Label>
                                    <Input
                                        id="prefix"
                                        name="prefix"
                                        type="number"
                                        inputMode="numeric"
                                        min={1}
                                        max={128}
                                        placeholder="32 / 128"
                                    />
                                    <InputError message={errors.prefix} />
                                </div>
                                <div className="grid gap-2">
                                    <Label htmlFor="note">
                                        {t('Note (optional)')}
                                    </Label>
                                    <Input
                                        id="note"
                                        name="note"
                                        maxLength={255}
                                        autoComplete="off"
                                    />
                                    <InputError message={errors.note} />
                                </div>
                                <Button
                                    type="submit"
                                    disabled={processing}
                                    className="md:mt-7"
                                >
                                    {processing ? <Spinner /> : <Plus />}
                                    {t('Add')}
                                </Button>
                            </>
                        )}
                    </Form>
                </Panel>
            )}

            <Panel
                flush
                title={t('Addresses')}
                description={tc(
                    ':count address|:count addresses',
                    addresses.length,
                )}
            >
                {addresses.length === 0 ? (
                    <div className="flex flex-col items-center gap-3 px-6 pt-4 pb-10 text-center">
                        <span className="flex size-14 items-center justify-center rounded-full bg-accent text-accent-foreground">
                            <Network className="size-6" />
                        </span>
                        <p className="text-sm text-muted-foreground">
                            {isAdmin
                                ? t(
                                      "No extra addresses yet. Every account uses the server's main address.",
                                  )
                                : t(
                                      "The admin hasn't given you any IP addresses yet.",
                                  )}
                        </p>
                    </div>
                ) : (
                    <div className="overflow-x-auto">
                        <table className={tableStyles.table}>
                            <thead className={tableStyles.head}>
                                <tr>
                                    <th className={tableStyles.th}>
                                        {t('Address')}
                                    </th>
                                    {isAdmin && (
                                        <th className={tableStyles.th}>
                                            {t('Owned by')}
                                        </th>
                                    )}
                                    <th className={tableStyles.th}>
                                        {t('Type')}
                                    </th>
                                    <th className={tableStyles.th}>
                                        {t('Used by')}
                                    </th>
                                    <th className={tableStyles.th}>
                                        {t('Note')}
                                    </th>
                                    <th className={tableStyles.th}>
                                        <span className="sr-only">
                                            {t('Actions')}
                                        </span>
                                    </th>
                                </tr>
                            </thead>
                            <tbody className="divide-y">
                                {addresses.map((row) => (
                                    <tr
                                        key={row.id}
                                        className={`${tableStyles.row} align-top`}
                                    >
                                        <td className={tableStyles.td}>
                                            <span className="font-mono text-sm">
                                                {row.address}/{row.prefix}
                                            </span>
                                            <p className="text-xs text-muted-foreground">
                                                {t('IPv:version', {
                                                    version: row.version,
                                                })}
                                                {!row.added &&
                                                    ` · ${t('already on the server')}`}
                                            </p>
                                        </td>
                                        {isAdmin && (
                                            <td className={tableStyles.td}>
                                                {row.owner?.username ??
                                                    t('Admin')}
                                            </td>
                                        )}
                                        <td className={tableStyles.td}>
                                            {row.dedicated
                                                ? t('Dedicated (one account)')
                                                : t('Shared')}
                                        </td>
                                        <td className={tableStyles.td}>
                                            {row.accounts.length > 0 ? (
                                                row.accounts.join(', ')
                                            ) : (
                                                <span className="text-muted-foreground">
                                                    —
                                                </span>
                                            )}
                                        </td>
                                        <td
                                            className={`${tableStyles.td} text-muted-foreground`}
                                        >
                                            {row.note ?? '—'}
                                        </td>
                                        <td className={tableStyles.td}>
                                            <div className="flex justify-end gap-1">
                                                <Button
                                                    variant="ghost"
                                                    size="icon"
                                                    aria-label={t(
                                                        'Edit :address',
                                                        {
                                                            address:
                                                                row.address,
                                                        },
                                                    )}
                                                    onClick={() =>
                                                        setEditing(row)
                                                    }
                                                >
                                                    <Pencil />
                                                </Button>
                                                {isAdmin && (
                                                    <Button
                                                        variant="ghost"
                                                        size="icon"
                                                        aria-label={t(
                                                            'Delete :name',
                                                            {
                                                                name: row.address,
                                                            },
                                                        )}
                                                        disabled={
                                                            row.accounts
                                                                .length > 0
                                                        }
                                                        onClick={() =>
                                                            setRemoving(row)
                                                        }
                                                    >
                                                        <Trash2 />
                                                    </Button>
                                                )}
                                            </div>
                                        </td>
                                    </tr>
                                ))}
                            </tbody>
                        </table>
                    </div>
                )}
            </Panel>

            {isAdmin && (
                <ServerAddresses
                    serverAddresses={serverAddresses}
                    registered={addresses.map((row) => row.address)}
                />
            )}

            <Dialog
                open={editing !== null}
                onOpenChange={(open) => !open && setEditing(null)}
            >
                <DialogContent className="rounded-2xl">
                    {editing && (
                        <EditForm
                            key={editing.id}
                            row={editing}
                            routes={routes}
                            resellers={isAdmin ? resellers : null}
                            onSuccess={() => setEditing(null)}
                        />
                    )}
                </DialogContent>
            </Dialog>

            <Dialog
                open={removing !== null}
                onOpenChange={(open) => !open && setRemoving(null)}
            >
                <DialogContent className="rounded-2xl">
                    {removing && (
                        <Form
                            {...adminIpAddresses.destroy.form(removing.id)}
                            options={{ preserveScroll: true }}
                            onSuccess={() => setRemoving(null)}
                            className="grid gap-4"
                        >
                            {({ processing, errors }) => (
                                <>
                                    <DialogHeader>
                                        <DialogTitle>
                                            {t('Delete :name?', {
                                                name: removing.address,
                                            })}
                                        </DialogTitle>
                                        <DialogDescription>
                                            {removing.added
                                                ? t(
                                                      "This address is removed from the server's network interface.",
                                                  )
                                                : t(
                                                      "This address stays on the server; it just can't be given to accounts anymore.",
                                                  )}
                                        </DialogDescription>
                                    </DialogHeader>
                                    <InputError message={errors.address} />
                                    <DialogFooter className="gap-2">
                                        <DialogClose asChild>
                                            <Button
                                                type="button"
                                                variant="secondary"
                                            >
                                                {t('Cancel')}
                                            </Button>
                                        </DialogClose>
                                        <Button
                                            type="submit"
                                            variant="destructive"
                                            disabled={processing}
                                        >
                                            {processing && <Spinner />}
                                            {t('Delete address')}
                                        </Button>
                                    </DialogFooter>
                                </>
                            )}
                        </Form>
                    )}
                </DialogContent>
            </Dialog>
        </>
    );
}

/**
 * Changes who an address belongs to (administrators only), whether it is
 * dedicated, and its note.
 */
function EditForm({
    row,
    routes,
    resellers,
    onSuccess,
}: {
    row: IpAddressRow;
    routes: typeof adminIpAddresses | typeof resellerIpAddresses;
    resellers: Reseller[] | null;
    onSuccess: () => void;
}) {
    const [owner, setOwner] = useState(
        row.owner === null ? administrators : String(row.owner.id),
    );
    const [dedicated, setDedicated] = useState(row.dedicated);

    return (
        <Form
            {...routes.update.form(row.id)}
            options={{ preserveScroll: true }}
            onSuccess={onSuccess}
            className="grid gap-4"
        >
            {({ processing, errors }) => (
                <>
                    <DialogHeader>
                        <DialogTitle>
                            {t('Edit :address', { address: row.address })}
                        </DialogTitle>
                        <DialogDescription>
                            {t(
                                'A dedicated address is for one account only; a shared address can be used by several accounts.',
                            )}
                        </DialogDescription>
                    </DialogHeader>

                    {resellers !== null && (
                        <div className="grid gap-2">
                            <Label htmlFor="owner_id">{t('Owned by')}</Label>
                            <input
                                type="hidden"
                                name="owner_id"
                                value={owner === administrators ? '' : owner}
                            />
                            <Select value={owner} onValueChange={setOwner}>
                                <SelectTrigger
                                    id="owner_id"
                                    className="w-full rounded-xl bg-card px-3.5 data-[size=default]:h-11"
                                >
                                    <SelectValue />
                                </SelectTrigger>
                                <SelectContent className="rounded-xl">
                                    <SelectItem value={administrators}>
                                        {t(
                                            'Admin (for accounts owned by the admin)',
                                        )}
                                    </SelectItem>
                                    {resellers.map((reseller) => (
                                        <SelectItem
                                            key={reseller.id}
                                            value={String(reseller.id)}
                                        >
                                            {t('Reseller :username', {
                                                username: reseller.username,
                                            })}
                                        </SelectItem>
                                    ))}
                                </SelectContent>
                            </Select>
                            <p className="text-xs text-muted-foreground">
                                {t(
                                    'The owner can only be changed while no account uses this address.',
                                )}
                            </p>
                            <InputError message={errors.owner_id} />
                        </div>
                    )}

                    <div>
                        <input
                            type="hidden"
                            name="dedicated"
                            value={dedicated ? 1 : 0}
                        />
                        <div className="flex items-start gap-3">
                            <Checkbox
                                id="dedicated"
                                checked={dedicated}
                                onCheckedChange={(checked) =>
                                    setDedicated(checked === true)
                                }
                                className="mt-0.5"
                            />
                            <div className="grid gap-1">
                                <Label htmlFor="dedicated">
                                    {t('Dedicated')}
                                </Label>
                                <p className="text-xs text-muted-foreground">
                                    {t(
                                        'Only one account may use this address.',
                                    )}
                                </p>
                            </div>
                        </div>
                        <InputError message={errors.dedicated} />
                    </div>

                    <div className="grid gap-2">
                        <Label htmlFor="edit-note">{t('Note')}</Label>
                        <Input
                            id="edit-note"
                            name="note"
                            maxLength={255}
                            defaultValue={row.note ?? ''}
                        />
                        <InputError message={errors.note} />
                    </div>

                    <InputError message={errors.address} />

                    <DialogFooter className="gap-2">
                        <DialogClose asChild>
                            <Button type="button" variant="secondary">
                                {t('Cancel')}
                            </Button>
                        </DialogClose>
                        <Button type="submit" disabled={processing}>
                            {processing && <Spinner />}
                            {t('Save')}
                        </Button>
                    </DialogFooter>
                </>
            )}
        </Form>
    );
}

/**
 * The global addresses the server's interfaces have, as the agent reports
 * them; loaded after the page.
 */
function ServerAddresses({
    serverAddresses,
    registered,
}: {
    serverAddresses?: ServerAddress[] | null;
    registered: string[];
}) {
    return (
        <Panel
            flush
            title={t('Addresses on the server')}
            description={t(
                "What the server's network interfaces have right now. The main address can't be given to accounts: other websites are served on it.",
            )}
        >
            {serverAddresses === undefined ? (
                <div className="grid animate-pulse gap-3 px-6 pt-2 pb-6">
                    <div className="h-4 w-1/2 rounded bg-muted" />
                    <div className="h-4 w-1/3 rounded bg-muted" />
                </div>
            ) : serverAddresses === null ? (
                <p className="px-6 pb-6 text-sm text-muted-foreground">
                    {t(
                        "The agent can't be reached, so the server's addresses can't be shown.",
                    )}
                </p>
            ) : (
                <div className="overflow-x-auto">
                    <table className={tableStyles.table}>
                        <thead className={tableStyles.head}>
                            <tr>
                                <th className={tableStyles.th}>
                                    {t('Address')}
                                </th>
                                <th className={tableStyles.th}>
                                    {t('Interface')}
                                </th>
                                <th className={tableStyles.th}>
                                    {t('Description')}
                                </th>
                            </tr>
                        </thead>
                        <tbody className="divide-y">
                            {serverAddresses.map((address) => (
                                <tr
                                    key={address.address}
                                    className={tableStyles.row}
                                >
                                    <td
                                        className={`${tableStyles.td} font-mono text-sm`}
                                    >
                                        {address.address}/{address.prefix}
                                    </td>
                                    <td className={tableStyles.td}>
                                        {address.interface}
                                    </td>
                                    <td
                                        className={`${tableStyles.td} text-muted-foreground`}
                                    >
                                        {[
                                            address.primary &&
                                                !address.added &&
                                                t('main address'),
                                            address.added &&
                                                t('added by RAYXO'),
                                            registered.includes(
                                                address.address,
                                            ) && t('registered in the panel'),
                                        ]
                                            .filter(Boolean)
                                            .join(' · ') || '—'}
                                    </td>
                                </tr>
                            ))}
                        </tbody>
                    </table>
                </div>
            )}
        </Panel>
    );
}
