import { Form, Head, Link } from '@inertiajs/react';
import { useState } from 'react';
import { UserPlus } from 'lucide-react';
import InputError from '@/components/input-error';
import { PackageSelect } from '@/components/package-select';
import { PageHeader } from '@/components/page-header';
import { Panel } from '@/components/panel';
import PasswordInput from '@/components/password-input';
import TextLink from '@/components/text-link';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Spinner } from '@/components/ui/spinner';
import {
    Select,
    SelectContent,
    SelectItem,
    SelectTrigger,
    SelectValue,
} from '@/components/ui/select';
import { roleLabel } from '@/lib/format';
import { t, tk } from '@/lib/i18n';
import type { TranslationKey } from '@/lib/i18n';
import { accountRoutes, packageRoutes } from '@/lib/scoped-routes';
import type { AccountScope } from '@/lib/scoped-routes';
import type { PackageOption, Role } from '@/types';

/** What each kind of account is, for the administrator's choice. */
const roleDescriptions: Record<Role, TranslationKey> = {
    user: tk(
        'Hosting account: websites, email, databases and files, with its own Linux user on the server.',
    ),
    reseller: tk(
        'Reseller: creates and manages its own hosting accounts within the allowance of its reseller package. It has no websites of its own; for that it creates a hosting account and signs in as that account.',
    ),
    admin: tk('Administrator: manages the whole server and all accounts.'),
};

export default function AccountsCreate({
    scope,
    passwordRules,
    packages,
    resellerPackages,
}: {
    scope: AccountScope;
    passwordRules: string;
    packages: PackageOption[];
    resellerPackages: PackageOption[] | null;
}) {
    const routes = accountRoutes(scope);
    const [role, setRole] = useState<Role>('user');
    const isHosting = role === 'user';

    return (
        <>
            <Head title={t('Create account')} />

            <PageHeader
                title={t('Create account')}
                description={
                    scope === 'admin'
                        ? t(
                              'A new hosting account, reseller or administrator. The server sets up hosting accounts in the background; the account can sign in once its status is active.',
                          )
                        : t(
                              'A new hosting account of your own. The server sets it up in the background, and the account can sign in once its status is active.',
                          )
                }
            />

            <Form
                {...routes.store.form()}
                resetOnError={['password', 'password_confirmation']}
                className="grid max-w-4xl gap-6"
            >
                {({ processing, errors }) => (
                    <>
                        <input type="hidden" name="role" value={role} />

                        {scope === 'admin' && (
                            <Panel
                                title={t('Account type')}
                                description={t(roleDescriptions[role])}
                            >
                                <div className="grid gap-2">
                                    <Label htmlFor="role">{t('Type')}</Label>
                                    <Select
                                        value={role}
                                        onValueChange={(value) =>
                                            setRole(value as Role)
                                        }
                                    >
                                        <SelectTrigger
                                            id="role"
                                            className="w-full rounded-xl bg-card px-3.5 data-[size=default]:h-11 md:max-w-sm"
                                        >
                                            <SelectValue />
                                        </SelectTrigger>
                                        <SelectContent className="rounded-xl">
                                            {(
                                                [
                                                    'user',
                                                    'reseller',
                                                    'admin',
                                                ] as Role[]
                                            ).map((option) => (
                                                <SelectItem
                                                    key={option}
                                                    value={option}
                                                >
                                                    {option === 'user'
                                                        ? t('Hosting account')
                                                        : roleLabel(option)}
                                                </SelectItem>
                                            ))}
                                        </SelectContent>
                                    </Select>
                                    <InputError message={errors.role} />
                                </div>
                            </Panel>
                        )}

                        <Panel
                            title={t('Account details')}
                            description={
                                isHosting
                                    ? t(
                                          'The username is also used as the name of the Linux user on the server.',
                                      )
                                    : t(
                                          'The username is used to sign in to the panel.',
                                      )
                            }
                        >
                            <div className="grid gap-5 md:grid-cols-2">
                                <div className="grid gap-2 md:col-span-2">
                                    <Label htmlFor="username">
                                        {t('Username')}
                                    </Label>
                                    <Input
                                        id="username"
                                        name="username"
                                        required
                                        autoFocus
                                        autoComplete="off"
                                        autoCapitalize="none"
                                        spellCheck={false}
                                        maxLength={16}
                                        placeholder={t('e.g. budi')}
                                        className="md:max-w-sm"
                                    />
                                    <p className="text-xs text-muted-foreground">
                                        {t(
                                            '3–16 lowercase letters and digits, starting with a letter. It cannot be changed after the account is created.',
                                        )}
                                    </p>
                                    <InputError message={errors.username} />
                                </div>

                                <div className="grid gap-2">
                                    <Label htmlFor="name">{t('Name')}</Label>
                                    <Input
                                        id="name"
                                        name="name"
                                        required
                                        autoComplete="off"
                                        placeholder={t('Full name')}
                                    />
                                    <InputError message={errors.name} />
                                </div>

                                <div className="grid gap-2">
                                    <Label htmlFor="email">{t('Email')}</Label>
                                    <Input
                                        id="email"
                                        type="email"
                                        name="email"
                                        required
                                        autoComplete="off"
                                        placeholder="email@example.com"
                                    />
                                    <InputError message={errors.email} />
                                </div>
                            </div>
                        </Panel>

                        {role === 'reseller' && resellerPackages && (
                            <Panel
                                title={t('Reseller package')}
                                description={t(
                                    'How many accounts and how much quota this reseller may hand out. No package means no limits.',
                                )}
                            >
                                <div className="grid gap-2">
                                    <Label htmlFor="reseller_package_id">
                                        {t('Reseller package')}
                                    </Label>
                                    <PackageSelect
                                        id="reseller_package_id"
                                        name="reseller_package_id"
                                        packages={resellerPackages}
                                        invalid={Boolean(
                                            errors.reseller_package_id,
                                        )}
                                    />
                                    <InputError
                                        message={errors.reseller_package_id}
                                    />
                                </div>
                            </Panel>
                        )}

                        {isHosting && (
                            <Panel
                                title={t('Package')}
                                description={t(
                                    'The limits that apply to this account. No package means no limits.',
                                )}
                            >
                                <div className="grid gap-2">
                                    <Label htmlFor="package_id">
                                        {t('Package')}
                                    </Label>
                                    <PackageSelect
                                        id="package_id"
                                        packages={packages}
                                        invalid={Boolean(errors.package_id)}
                                    />
                                    {packages.length === 0 && (
                                        <p className="text-xs text-muted-foreground">
                                            {t(
                                                'No packages yet. :create to limit accounts.',
                                                {
                                                    create: (
                                                        <TextLink
                                                            href={packageRoutes(
                                                                scope,
                                                            ).create()}
                                                        >
                                                            {t(
                                                                'Create a package',
                                                            )}
                                                        </TextLink>
                                                    ),
                                                },
                                            )}
                                        </p>
                                    )}
                                    <InputError message={errors.package_id} />
                                </div>
                            </Panel>
                        )}

                        {isHosting && (
                            <Panel
                                title={t('Website')}
                                description={t(
                                    'Optional. The main domain is set up as the first website once the account is created.',
                                )}
                            >
                                <div className="grid gap-2">
                                    <Label htmlFor="domain">
                                        {t('Main domain')}
                                    </Label>
                                    <Input
                                        id="domain"
                                        name="domain"
                                        autoComplete="off"
                                        autoCapitalize="none"
                                        spellCheck={false}
                                        maxLength={253}
                                        placeholder="example.com"
                                        className="md:max-w-md"
                                    />
                                    <p className="text-xs text-muted-foreground">
                                        {t(
                                            'Enter it without www, since www comes with it automatically.',
                                        )}
                                    </p>
                                    <InputError message={errors.domain} />
                                </div>
                            </Panel>
                        )}

                        <Panel
                            title={t('Password')}
                            description={t('Used to sign in to the panel.')}
                        >
                            <div className="grid gap-5 md:grid-cols-2">
                                <div className="grid gap-2">
                                    <Label htmlFor="password">
                                        {t('Password')}
                                    </Label>
                                    <PasswordInput
                                        id="password"
                                        name="password"
                                        required
                                        autoComplete="new-password"
                                        placeholder={t('Password')}
                                        passwordrules={passwordRules}
                                    />
                                    <InputError message={errors.password} />
                                </div>

                                <div className="grid gap-2">
                                    <Label htmlFor="password_confirmation">
                                        {t('Repeat password')}
                                    </Label>
                                    <PasswordInput
                                        id="password_confirmation"
                                        name="password_confirmation"
                                        required
                                        autoComplete="new-password"
                                        placeholder={t('Repeat password')}
                                        passwordrules={passwordRules}
                                    />
                                    <InputError
                                        message={errors.password_confirmation}
                                    />
                                </div>
                            </div>
                        </Panel>

                        <div className="flex items-center gap-2">
                            <Button
                                type="submit"
                                size="lg"
                                disabled={processing}
                            >
                                {processing ? <Spinner /> : <UserPlus />}
                                {t('Create account')}
                            </Button>
                            <Button variant="ghost" size="lg" asChild>
                                <Link href={routes.index()}>{t('Cancel')}</Link>
                            </Button>
                        </div>
                    </>
                )}
            </Form>
        </>
    );
}
