// A fixture for tests/Unit/UiTranslationsTest: each kind of text the
// checker must refuse, next to the forms it must accept.

const toast = { error: (message: string): string => message };

function t(text: string): string {
    return text;
}

function tk(text: string): string {
    return text;
}

const menu = [{ label: 'Every minute' }, { label: tk('Every hour') }];

const early = t('Too early');

export function Fixture({ busy }: { busy: boolean }) {
    const fail = () => toast.error('Something broke');

    return (
        <div title="Server status" onClick={fail}>
            Save changes
            <input placeholder="Search a domain" />
            <span>{busy ? 'Working' : t('Idle')}</span>
            <span>{t('Saved')}</span>
            <code>example.com</code>
            <span>{menu.length} PHP</span>
            {early}
        </div>
    );
}

export function describe(): string {
    return 'Akun ini tidak aktif';
}
