import { Form, Head } from '@inertiajs/react';
import { Check, Trash2 } from 'lucide-react';
import { useState } from 'react';
import InputError from '@/components/input-error';
import type { CheckedNameserver } from '@/components/nameserver-check';
import {
    NameserverCheck,
    SaveNameserversAnyway,
} from '@/components/nameserver-check';
import { PageHeader } from '@/components/page-header';
import { Panel } from '@/components/panel';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { StatusBadge } from '@/components/status-badge';
import { Spinner } from '@/components/ui/spinner';
import type { Branding } from '@/lib/branding';
import { t } from '@/lib/i18n';
import { update } from '@/routes/reseller/branding';
import { update as updateLoginDomain } from '@/routes/reseller/branding/login-domain';
import { update as updateNameservers } from '@/routes/reseller/branding/nameservers';

const defaultColor = '#086cf0';

/**
 * A reseller's own look of the panel for itself and its accounts, and the
 * nameservers of its accounts' zones.
 */
export default function ResellerBranding({
    branding,
    nameservers,
    panelNameservers,
    nameserverCheck,
    nameserverAddresses,
    serverIp,
    loginDomain,
}: {
    branding: Branding;
    nameservers: string[];
    panelNameservers: string[];
    /** Missing while public DNS is asked, null without own nameservers. */
    nameserverCheck?: CheckedNameserver[] | null;
    /** Of the DNS servers of the cluster, or of this server without one. */
    nameserverAddresses: string[];
    serverIp: string | null;
    /** The domain the panel answers at for the reseller, and how far it got. */
    loginDomain: {
        domain: string;
        status: 'pending' | 'active' | 'failed';
        error: string | null;
    } | null;
}) {
    const [color, setColor] = useState(branding.color ?? '');
    const [removeLogo, setRemoveLogo] = useState(false);

    return (
        <>
            <Head title={t('Branding')} />

            <PageHeader
                title={t('Branding')}
                description={t(
                    'Your name, color and logo replace RAYXO in the panel, for you and all your accounts.',
                )}
            />

            <Panel
                title={t('Appearance')}
                description={t(
                    'Leave the name and color empty to use the RAYXO look.',
                )}
            >
                <Form
                    {...update.form()}
                    options={{ preserveScroll: true }}
                    onSuccess={() => setRemoveLogo(false)}
                    className="grid max-w-2xl gap-5"
                >
                    {({ processing, errors }) => (
                        <>
                            <div className="grid gap-2">
                                <Label htmlFor="brand_name">{t('Name')}</Label>
                                <Input
                                    id="brand_name"
                                    name="brand_name"
                                    maxLength={40}
                                    autoComplete="off"
                                    defaultValue={branding.name ?? ''}
                                    placeholder={t('e.g. MyWeb Hosting')}
                                />
                                <InputError message={errors.brand_name} />
                            </div>

                            <div className="grid gap-2">
                                <Label htmlFor="brand_color">
                                    {t('Color')}
                                </Label>
                                <div className="flex items-center gap-3">
                                    <input
                                        type="color"
                                        aria-label={t('Pick a color')}
                                        value={color || defaultColor}
                                        onChange={(event) =>
                                            setColor(event.target.value)
                                        }
                                        className="size-10 cursor-pointer rounded-lg border bg-card p-1"
                                    />
                                    <Input
                                        id="brand_color"
                                        name="brand_color"
                                        value={color}
                                        onChange={(event) =>
                                            setColor(event.target.value)
                                        }
                                        maxLength={7}
                                        placeholder={defaultColor}
                                        className="max-w-36 font-mono"
                                    />
                                    {color !== '' && (
                                        <Button
                                            type="button"
                                            variant="ghost"
                                            size="sm"
                                            onClick={() => setColor('')}
                                        >
                                            {t('RAYXO color')}
                                        </Button>
                                    )}
                                </div>
                                <p className="text-xs text-muted-foreground">
                                    {t(
                                        'Used for buttons, links and the active menu item.',
                                    )}
                                </p>
                                <InputError message={errors.brand_color} />
                            </div>

                            <div className="grid gap-2">
                                <Label htmlFor="logo">{t('Logo')}</Label>
                                {branding.logo_url && (
                                    <div className="flex items-center gap-4">
                                        <img
                                            src={branding.logo_url}
                                            alt={t('Current logo')}
                                            className="size-14 rounded-xl border bg-card object-contain p-1"
                                        />
                                        <div className="flex items-center gap-2">
                                            <Checkbox
                                                id="remove_logo"
                                                checked={removeLogo}
                                                onCheckedChange={(checked) =>
                                                    setRemoveLogo(
                                                        checked === true,
                                                    )
                                                }
                                            />
                                            <Label
                                                htmlFor="remove_logo"
                                                className="font-normal"
                                            >
                                                {t('Remove logo')}
                                            </Label>
                                            <input
                                                type="hidden"
                                                name="remove_logo"
                                                value={removeLogo ? 1 : 0}
                                            />
                                        </div>
                                    </div>
                                )}
                                <Input
                                    id="logo"
                                    name="logo"
                                    type="file"
                                    accept="image/png,image/jpeg,image/webp"
                                />
                                <p className="text-xs text-muted-foreground">
                                    {t(
                                        'PNG, JPEG or WebP, at most 512 KB and 2000 × 2000 pixels. A square logo looks best.',
                                    )}
                                </p>
                                <InputError message={errors.logo} />
                            </div>

                            <div>
                                <Button type="submit" disabled={processing}>
                                    {processing ? <Spinner /> : <Check />}
                                    {t('Save appearance')}
                                </Button>
                            </div>
                        </>
                    )}
                </Form>
            </Panel>

            <Panel
                title={t('Login domain')}
                description={t(
                    "You and your customers can sign in to the panel at your own domain, such as panel.yourdomain.com, with a Let's Encrypt certificate.",
                )}
            >
                <div className="grid max-w-2xl gap-5">
                    {loginDomain && (
                        <div className="grid gap-2 rounded-xl border p-4">
                            <div className="flex flex-wrap items-center gap-3">
                                <a
                                    href={`https://${loginDomain.domain}/`}
                                    target="_blank"
                                    rel="noreferrer"
                                    className="font-mono text-sm font-semibold underline-offset-4 hover:underline"
                                >
                                    https://{loginDomain.domain}/
                                </a>
                                <StatusBadge
                                    status={
                                        loginDomain.status === 'active'
                                            ? 'active'
                                            : loginDomain.status === 'failed'
                                              ? 'failed'
                                              : 'pending'
                                    }
                                    label={
                                        loginDomain.status === 'active'
                                            ? t('Active')
                                            : loginDomain.status === 'failed'
                                              ? t('Failed')
                                              : t('Setting up')
                                    }
                                />
                            </div>
                            {loginDomain.error && (
                                <p className="text-sm text-destructive">
                                    {loginDomain.error}
                                </p>
                            )}
                        </div>
                    )}
                    <Form
                        {...updateLoginDomain.form()}
                        options={{ preserveScroll: true }}
                        className="grid gap-4"
                    >
                        {({ processing, errors }) => (
                            <>
                                <div className="grid gap-2">
                                    <Label htmlFor="login_domain">
                                        {t('Domain')}
                                    </Label>
                                    <Input
                                        id="login_domain"
                                        name="login_domain"
                                        autoComplete="off"
                                        defaultValue={loginDomain?.domain ?? ''}
                                        placeholder="panel.yourdomain.com"
                                        className="font-mono"
                                    />
                                    <p className="text-xs text-muted-foreground">
                                        {t(
                                            "Point this domain's A record to :address first, without a proxy such as Cloudflare, then save. Passkeys created at another panel address don't work on this domain; passwords and 2FA still do.",
                                            {
                                                address:
                                                    serverIp ??
                                                    t("the server's address"),
                                            },
                                        )}
                                    </p>
                                    <InputError message={errors.login_domain} />
                                </div>
                                <div className="flex flex-wrap gap-2">
                                    <Button type="submit" disabled={processing}>
                                        {processing ? <Spinner /> : <Check />}
                                        {loginDomain?.status === 'failed'
                                            ? t('Try again')
                                            : t('Save domain')}
                                    </Button>
                                </div>
                            </>
                        )}
                    </Form>
                    {loginDomain && (
                        <Form
                            {...updateLoginDomain.form()}
                            options={{ preserveScroll: true }}
                            transform={() => ({ login_domain: '' })}
                        >
                            {({ processing }) => (
                                <Button
                                    type="submit"
                                    variant="outline"
                                    disabled={processing}
                                >
                                    <Trash2 /> {t('Stop using this domain')}
                                </Button>
                            )}
                        </Form>
                    )}
                </div>
            </Panel>

            <Panel
                title={t('Nameservers')}
                description={t(
                    "The nameservers listed in the DNS zones of all your accounts. Leave them empty to use the panel's nameservers: :nameservers.",
                    { nameservers: panelNameservers.join(', ') },
                )}
            >
                <Form
                    {...updateNameservers.form()}
                    options={{ preserveScroll: true }}
                    className="grid max-w-2xl gap-5"
                >
                    {({ processing, errors }) => (
                        <>
                            <div className="grid gap-5 md:grid-cols-2">
                                <div className="grid gap-2">
                                    <Label htmlFor="ns1">
                                        {t('Nameserver 1')}
                                    </Label>
                                    <Input
                                        id="ns1"
                                        name="ns1"
                                        autoComplete="off"
                                        defaultValue={nameservers[0] ?? ''}
                                        placeholder="ns1.yourdomain.com"
                                        className="font-mono"
                                    />
                                    <InputError message={errors.ns1} />
                                </div>
                                <div className="grid gap-2">
                                    <Label htmlFor="ns2">
                                        {t('Nameserver 2')}
                                    </Label>
                                    <Input
                                        id="ns2"
                                        name="ns2"
                                        autoComplete="off"
                                        defaultValue={nameservers[1] ?? ''}
                                        placeholder="ns2.yourdomain.com"
                                        className="font-mono"
                                    />
                                    <InputError message={errors.ns2} />
                                </div>
                            </div>
                            <p className="text-sm text-muted-foreground">
                                {nameserverAddresses.length > 0
                                    ? t(
                                          'Register these names as nameservers (glue records) at your domain registrar, with the address :address, so that customer domains using them can be found.',
                                          {
                                              address:
                                                  nameserverAddresses.join(
                                                      ' / ',
                                                  ),
                                          },
                                      )
                                    : t(
                                          'Register these names as nameservers (glue records) at your domain registrar, so that customer domains using them can be found.',
                                      )}
                            </p>
                            <div>
                                <Button type="submit" disabled={processing}>
                                    {processing ? <Spinner /> : <Check />}
                                    {t('Save nameservers')}
                                </Button>
                            </div>
                            <SaveNameserversAnyway
                                message={errors.save_anyway}
                                processing={processing}
                            />
                            <NameserverCheck
                                checked={nameserverCheck}
                                prop="nameserverCheck"
                            />
                        </>
                    )}
                </Form>
            </Panel>
        </>
    );
}
