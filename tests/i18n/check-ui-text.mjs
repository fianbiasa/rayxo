// Reads the panel's React code with the TypeScript parser and reports, as
// JSON, the text that does not go through the translations:
//
//  - "untranslated": text shown in the UI without t(), tc() or tk() — JSX
//    text, text attributes (title, placeholder, aria-label, ...), strings
//    rendered as children, toast and confirm messages, and label-like
//    properties of objects;
//  - "indonesian": any string in the code that is written in Indonesian
//    (the translations live in lang/id.json, never in the code);
//  - "module_level": t() or tc() called outside a function, which would run
//    before the translations are loaded (tk() marks such text instead);
//  - "keys": every text given to t(), tc() and tk(), to check that
//    lang/id.json translates it.
//
// Usage: node tests/i18n/check-ui-text.mjs [folder] (from the project's
// root); the folder defaults to resources/js, the tests pass a fixture.

import fs from 'node:fs';
import path from 'node:path';
import ts from 'typescript';

const root = process.cwd();
const sourceDir = path.join(root, process.argv[2] ?? 'resources/js');
const generated = /^resources\/js\/(actions|routes|wayfinder)\//;

/** Attributes whose value is shown to people. */
const textAttributes = new Set([
    'alt',
    'aria-description',
    'aria-label',
    'aria-placeholder',
    'aria-roledescription',
    'aria-valuetext',
    'badge',
    'cancelLabel',
    'caption',
    'confirmLabel',
    'description',
    'emptyText',
    'heading',
    'help',
    'hint',
    'label',
    'message',
    'note',
    'placeholder',
    'submitLabel',
    'subtitle',
    'summary',
    'text',
    'title',
    'tooltip',
]);

/** Attributes that never hold text for people, even with spaces in them. */
const codeAttributes = new Set([
    'accept',
    'action',
    'autoComplete',
    'className',
    'd',
    'defaultValue',
    'download',
    'enterKeyHint',
    'form',
    'href',
    'htmlFor',
    'id',
    'inputMode',
    'key',
    'lang',
    'method',
    'name',
    'pattern',
    'points',
    'rel',
    'role',
    'sizes',
    'src',
    'srcSet',
    'style',
    'target',
    'transform',
    'type',
    'value',
    'viewBox',
]);

/** Properties of objects that hold text for people. */
const textProperties = new Set([
    'caption',
    'description',
    'emptyText',
    'heading',
    'help',
    'hint',
    'label',
    'message',
    'note',
    'placeholder',
    'subtitle',
    'summary',
    'text',
    'title',
    'tooltip',
]);

/** Calls whose first argument is shown to people. */
const messageCalls = /^(toast(\.\w+)?|(window\.)?(alert|confirm|prompt))$/;

/** Calls whose arguments are CSS classes. */
const classCalls = new Set(['cn', 'clsx', 'cva', 'twMerge']);

/** Names that read the same in every language. */
const sameInEveryLanguage = new Set([
    'Apache',
    'AWS',
    'ClamAV',
    'Composer',
    'cPanel',
    'cron',
    'CrowdSec',
    'DirectAdmin',
    'Dovecot',
    'Encrypt',
    'Git',
    'GitHub',
    'Gravatar',
    'ionCube',
    "Let's",
    'Laravel',
    'Lynis',
    'MariaDB',
    'ModSecurity',
    'MySQL',
    'Nginx',
    'Node.js',
    'OWASP',
    'phpMyAdmin',
    'Postfix',
    'PostgreSQL',
    'RAYXO',
    'rclone',
    'Redis',
    'Roundcube',
    'rspamd',
    'Telegram',
    'WHMCS',
    'WordPress',
]);

/**
 * Words only Indonesian has, so a string with one of them is Indonesian
 * text written in the code instead of in lang/id.json.
 */
const indonesianWords = new RegExp(
    `(^|[^\\p{L}])(${[
        'akan',
        'akun',
        'anda',
        'atau',
        'bahasa',
        'baru',
        'batal',
        'belum',
        'berhasil',
        'bisa',
        'buat',
        'dalam',
        'dan',
        'dari',
        'dengan',
        'detik',
        'di',
        'dihapus',
        'dibuat',
        'diubah',
        'gagal',
        'hapus',
        'hari',
        'harus',
        'itu',
        'jam',
        'juga',
        'kamu',
        'kata',
        'ke',
        'keluar',
        'kembali',
        'kosong',
        'lagi',
        'lihat',
        'masuk',
        'menit',
        'nama',
        'pada',
        'pengaturan',
        'pilih',
        'saja',
        'sandi',
        'sedang',
        'semua',
        'sendiri',
        'setiap',
        'simpan',
        'sudah',
        'tambah',
        'tanpa',
        'tidak',
        'tutup',
        'ubah',
        'untuk',
        'yang',
    ].join('|')})(?=$|[^\\p{L}])`,
    'iu',
);

const hasLetters = (text) => /\p{L}/u.test(text);

/**
 * Text that is not prose: a name that reads the same in every language
 * (PHP, MySQL), an acronym, or code such as a domain, a path, an address
 * or a cron schedule.
 */
function isTechnical(text) {
    return text
        .trim()
        .split(/\s+/)
        .every(
            (token) =>
                !hasLetters(token) ||
                sameInEveryLanguage.has(token) ||
                /^[A-Z0-9]{1,6}s?$/.test(token) ||
                /[./@:_=~*#\\<>{}[\]|$%0-9]/.test(token),
        );
}

function listFiles(directory) {
    const files = [];

    for (const entry of fs.readdirSync(directory, { withFileTypes: true })) {
        const full = path.join(directory, entry.name);
        const relative = path.relative(root, full).split(path.sep).join('/');

        if (entry.isDirectory()) {
            if (!generated.test(`${relative}/`)) {
                files.push(...listFiles(full));
            }
        } else if (
            /\.(ts|tsx)$/.test(entry.name) &&
            !entry.name.endsWith('.d.ts')
        ) {
            files.push(full);
        }
    }

    return files.sort((first, second) =>
        first < second ? -1 : first > second ? 1 : 0,
    );
}

/** The string pieces an expression shows: both sides of a ?:, ?? or ||. */
function literalPieces(node) {
    if (
        ts.isStringLiteral(node) ||
        ts.isNoSubstitutionTemplateLiteral(node) ||
        ts.isTemplateExpression(node)
    ) {
        return [node];
    }

    if (ts.isParenthesizedExpression(node)) {
        return literalPieces(node.expression);
    }

    if (ts.isConditionalExpression(node)) {
        return [
            ...literalPieces(node.whenTrue),
            ...literalPieces(node.whenFalse),
        ];
    }

    if (
        ts.isBinaryExpression(node) &&
        [
            ts.SyntaxKind.QuestionQuestionToken,
            ts.SyntaxKind.BarBarToken,
            ts.SyntaxKind.AmpersandAmpersandToken,
        ].includes(node.operatorToken.kind)
    ) {
        return [...literalPieces(node.left), ...literalPieces(node.right)];
    }

    return [];
}

/** The text of a literal; a template's text is its fixed parts. */
function textOf(node) {
    if (ts.isTemplateExpression(node)) {
        return [
            node.head.text,
            ...node.templateSpans.map((span) => span.literal.text),
        ].join(' ');
    }

    return node.text;
}

function calleeName(call) {
    return call.expression.getText();
}

/** Whether a node is the text given to t(), tc() or tk(). */
function isTranslationKey(node) {
    const parent = node.parent;

    return (
        parent !== undefined &&
        ts.isCallExpression(parent) &&
        ['t', 'tc', 'tk'].includes(calleeName(parent)) &&
        parent.arguments[0] === node
    );
}

function isInside(node, test) {
    for (
        let current = node.parent;
        current !== undefined;
        current = current.parent
    ) {
        if (test(current)) {
            return true;
        }
    }

    return false;
}

const isFunction = (node) =>
    ts.isFunctionLike(node) &&
    !ts.isFunctionTypeNode(node) &&
    !ts.isConstructorTypeNode(node);

const isClassCall = (node) =>
    ts.isCallExpression(node) && classCalls.has(calleeName(node));

const report = { untranslated: [], indonesian: [], module_level: [], keys: [] };

for (const file of listFiles(sourceDir)) {
    const relative = path.relative(root, file).split(path.sep).join('/');
    const source = ts.createSourceFile(
        file,
        fs.readFileSync(file, 'utf8'),
        ts.ScriptTarget.Latest,
        true,
        file.endsWith('.tsx') ? ts.ScriptKind.TSX : ts.ScriptKind.TS,
    );
    const lineOf = (node) =>
        source.getLineAndCharacterOfPosition(node.getStart(source)).line + 1;
    const flagged = new Set();

    const untranslated = (piece, rule) => {
        const text = textOf(piece).replace(/\s+/g, ' ').trim();

        if (
            flagged.has(piece) ||
            !hasLetters(text) ||
            isTechnical(text) ||
            isTranslationKey(piece)
        ) {
            return;
        }

        flagged.add(piece);
        report.untranslated.push({
            file: relative,
            line: lineOf(piece),
            rule,
            text,
        });
    };

    const visit = (node) => {
        if (
            ts.isImportDeclaration(node) ||
            ts.isExportDeclaration(node) ||
            ts.isTypeNode(node)
        ) {
            return;
        }

        if (
            ts.isCallExpression(node) &&
            ['t', 'tc', 'tk'].includes(calleeName(node))
        ) {
            const [key] = node.arguments;

            if (
                key !== undefined &&
                (ts.isStringLiteral(key) ||
                    ts.isNoSubstitutionTemplateLiteral(key))
            ) {
                report.keys.push({
                    file: relative,
                    line: lineOf(key),
                    key: key.text,
                });
            }

            if (calleeName(node) !== 'tk' && !isInside(node, isFunction)) {
                report.module_level.push({
                    file: relative,
                    line: lineOf(node),
                    text: key?.getText(source) ?? '',
                });
            }
        }

        if (ts.isJsxText(node)) {
            const text = node.text.replace(/\s+/g, ' ').trim();

            if (hasLetters(text) && !isTechnical(text)) {
                report.untranslated.push({
                    file: relative,
                    line: lineOf(node),
                    rule: 'jsx-text',
                    text,
                });
            }
        }

        if (ts.isJsxAttribute(node) && node.initializer !== undefined) {
            const name = node.name.getText(source);
            const value = ts.isJsxExpression(node.initializer)
                ? node.initializer.expression
                : node.initializer;

            for (const piece of value === undefined
                ? []
                : literalPieces(value)) {
                const text = textOf(piece).trim();

                if (
                    textAttributes.has(name) ||
                    (/\s/.test(text) &&
                        !codeAttributes.has(name) &&
                        !name.startsWith('data-'))
                ) {
                    untranslated(piece, `attribute ${name}`);
                }
            }
        }

        if (
            ts.isJsxExpression(node) &&
            node.expression !== undefined &&
            (ts.isJsxElement(node.parent) || ts.isJsxFragment(node.parent))
        ) {
            for (const piece of literalPieces(node.expression)) {
                untranslated(piece, 'jsx-expression');
            }
        }

        if (
            ts.isCallExpression(node) &&
            messageCalls.test(calleeName(node)) &&
            node.arguments[0] !== undefined
        ) {
            for (const piece of literalPieces(node.arguments[0])) {
                untranslated(piece, calleeName(node));
            }
        }

        if (
            ts.isPropertyAssignment(node) &&
            textProperties.has(
                node.name.getText(source).replace(/['"]/g, ''),
            ) &&
            !isInside(node, isClassCall)
        ) {
            for (const piece of literalPieces(node.initializer)) {
                untranslated(piece, `property ${node.name.getText(source)}`);
            }
        }

        if (
            (ts.isStringLiteral(node) ||
                ts.isNoSubstitutionTemplateLiteral(node) ||
                ts.isTemplateExpression(node) ||
                ts.isJsxText(node)) &&
            !isTranslationKey(node) &&
            !isInside(node, isClassCall)
        ) {
            const text = ts.isJsxText(node) ? node.text : textOf(node);

            if (indonesianWords.test(text)) {
                report.indonesian.push({
                    file: relative,
                    line: lineOf(node),
                    text: text.replace(/\s+/g, ' ').trim(),
                });
            }
        }

        ts.forEachChild(node, visit);
    };

    visit(source);
}

process.stdout.write(JSON.stringify(report));
