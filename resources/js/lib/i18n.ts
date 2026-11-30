import { router } from '@inertiajs/react';
import { createElement, Fragment, isValidElement } from 'react';
import type { ReactNode } from 'react';

/*
 * The panel's text is written in English in the code, like the server's
 * messages. Every other language has a file in lang/ (lang/id.json, the
 * one the server uses too) that maps the English text to its translation;
 * text missing there shows in English. Placeholders use Laravel's syntax:
 * ":name" in the text, { name: value } as the replacements.
 */

declare const translationKey: unique symbol;

/**
 * Text marked with tk() where it is defined (a list of labels, say), for
 * t() to translate where it is shown.
 */
export type TranslationKey = string & { readonly [translationKey]: true };

type IsUnion<Type, Whole = Type> = Type extends unknown
    ? [Whole] extends [Type]
        ? false
        : true
    : never;

/**
 * A single string literal. A string built at run time, or a choice of
 * literals, is refused: the test of the translations reads each text from
 * the code, so it has to be written out where t() is called.
 */
type LiteralText<Text extends string> = Text &
    (string extends Text
        ? never
        : true extends IsUnion<Text>
          ? never
          : unknown);

type TextReplacements = Record<string, string | number>;

type NodeReplacements = Record<string, ReactNode>;

const dictionaries = import.meta.glob<Record<string, string>>('/lang/*.json', {
    import: 'default',
});

/** How each language writes dates and numbers. */
const intlLocales: Record<string, string> = {
    en: 'en-US',
    id: 'id-ID',
};

let currentLocale = 'en';
let lines: Record<string, string> = {};

/**
 * Load the translations of the page's language (the lang attribute the
 * server sets) before the app first renders. Changing the language reloads
 * the page, so they are loaded once.
 */
export async function loadTranslations(locale: string): Promise<void> {
    const load = dictionaries[`/lang/${locale}.json`];

    currentLocale = locale;
    lines = load === undefined ? {} : await load();
}

/**
 * Load the page again when a visit brings a page in another language than
 * the translations loaded: signing in to an account that has a language of
 * its own, signing out, or a language picked in another tab. Inertia leaves
 * out visits that stay on the same address (a saved form, a poll), so they
 * never reload and lose what is being typed; switching the language
 * reloads by itself. A page just loaded never reloads, so it cannot loop.
 */
export function reloadWhenTheLanguageChanges(): void {
    router.on('navigate', (event) => {
        const { page, type } = event.detail;

        if (type !== 'initial' && page.props.locale !== currentLocale) {
            window.location.reload();
        }
    });
}

/** The language the panel is shown in, such as "id". */
export function currentLanguage(): string {
    return currentLocale;
}

/** The locale for Intl formatting of dates and numbers, such as "id-ID". */
export function intlLocale(): string {
    return intlLocales[currentLocale] ?? currentLocale;
}

/**
 * Translate a text: t('Save'), t('Delete :name?', { name }). A replacement
 * may be a React element, such as <code>, which makes the result a node.
 */
export function t<Text extends string>(
    key: LiteralText<Text>,
    replacements?: TextReplacements,
): string;
export function t<Text extends string>(
    key: LiteralText<Text>,
    replacements: NodeReplacements,
): ReactNode;
export function t(key: TranslationKey, replacements?: TextReplacements): string;
export function t(
    key: TranslationKey,
    replacements: NodeReplacements,
): ReactNode;
export function t(key: string, replacements: NodeReplacements = {}): ReactNode {
    return replace(lineFor(key), replacements);
}

/**
 * Translate a text that depends on a number, with Laravel's plural
 * syntax: tc(':count domain|:count domains', count). The count is a
 * replacement too, written the way the language writes numbers (a count
 * the server left out shows as it is rather than breaking the page).
 */
export function tc<Text extends string>(
    key: LiteralText<Text>,
    count: number,
    replacements?: TextReplacements,
): string;
export function tc<Text extends string>(
    key: LiteralText<Text>,
    count: number,
    replacements: NodeReplacements,
): ReactNode;
export function tc(
    key: string,
    count: number,
    replacements: NodeReplacements = {},
): ReactNode {
    return replace(choose(lineFor(key), count), {
        count: Number.isFinite(count)
            ? count.toLocaleString(intlLocale())
            : String(count),
        ...replacements,
    });
}

/**
 * Mark a text for translation where it is defined but shown elsewhere;
 * t() translates it when it is shown.
 */
export function tk<Text extends string>(
    key: LiteralText<Text>,
): TranslationKey {
    return key as unknown as TranslationKey;
}

function lineFor(key: string): string {
    const line = lines[key];

    return line === undefined || line === '' ? key : line;
}

/**
 * Put the replacements in place of their placeholders, in one pass, so a
 * replacement that contains a colon is never replaced again. Like Laravel,
 * ":Name" gives the value with a capital and ":NAME" in capitals.
 */
function replace(line: string, replacements: NodeReplacements): ReactNode {
    const values = new Map<string, ReactNode>();

    for (const [name, value] of Object.entries(replacements)) {
        if (typeof value === 'string' || typeof value === 'number') {
            const text = String(value);

            values.set(name.toUpperCase(), text.toUpperCase());
            values.set(capitalize(name), capitalize(text));
        }

        values.set(name, value);
    }

    if (values.size === 0) {
        return line;
    }

    const names = [...values.keys()]
        .sort((first, second) => second.length - first.length)
        .map((name) => name.replace(/[.*+?^${}()|[\]\\]/g, '\\$&'));
    const parts = line.split(new RegExp(`:(${names.join('|')})`, 'g'));
    const nodes: ReactNode[] = parts.map((part, index) =>
        index % 2 === 1 ? values.get(part) : part,
    );

    if (nodes.every((node) => !isValidElement(node))) {
        return nodes
            .map((node) =>
                typeof node === 'string' || typeof node === 'number'
                    ? String(node)
                    : '',
            )
            .join('');
    }

    return createElement(Fragment, null, ...nodes);
}

/**
 * Pick the form of a plural text for a count, as Laravel does: an exact
 * ({0}) or ranged ([2,*]) form first, else the language's plural rule
 * (English has one form for 1 and one for the rest; Indonesian one only).
 */
function choose(line: string, count: number): string {
    const segments = line.split('|');

    for (const segment of segments) {
        const match = /^[{[]([^[\]{}]*)[}\]]([\s\S]*)$/.exec(segment);

        if (match !== null && matches(match[1], count)) {
            return match[2].trim();
        }
    }

    const forms = segments.map((segment) =>
        segment.replace(/^[{[]([^[\]{}]*)[}\]]/, '').trim(),
    );
    const index = currentLocale === 'en' && count !== 1 ? 1 : 0;

    return forms[index] ?? forms[0];
}

function matches(condition: string, count: number): boolean {
    if (!condition.includes(',')) {
        return Number(condition) === count;
    }

    const [from, to] = condition.split(',', 2).map((value) => value.trim());

    return (
        (from === '*' || count >= Number(from)) &&
        (to === '*' || count <= Number(to))
    );
}

function capitalize(text: string): string {
    return text.charAt(0).toUpperCase() + text.slice(1);
}
