import js from '@eslint/js';
import jsxA11y from 'eslint-plugin-jsx-a11y';
import reactHooks from 'eslint-plugin-react-hooks';
import globals from 'globals';
import tseslint from 'typescript-eslint';

// JSX attributes whose string value a user reads or hears (no-restricted-syntax below).
const TEXT_ATTRIBUTE =
  'JSXAttribute[name.name=/^(aria-label|aria-description|title|placeholder|alt|heading|body|description|kicker|tooltip|textValue|errorMessage|emptyMessage|actionLabel|[a-zA-Z]*(Label|Message|Text))$|^label$/]';

// The direction of imports between the top-level folders of src/ (FEAT-070, ADR 0023): a folder may
// import only the folders listed for it, so the graph has no cycle. `errors` reaches `api` only for
// the generated error codes, which sit below both. The test files and the test support files are
// exempt: a page test renders the whole app on the mock.
const TEXT_MESSAGE = 'User-facing text belongs in the message catalogs (src/i18n): use formatMessage or <FormattedMessage>.';
// The rules of the .tsx files of src/ against literal user-facing text. The layer blocks repeat
// them: a later block replaces the options of a rule, it does not add to them.
const TEXT_RULES = [
  { selector: 'JSXText[value=/[A-Za-z]/]', message: TEXT_MESSAGE },
  {
    selector: [
      ':matches(JSXElement, JSXFragment) > JSXExpressionContainer > Literal[value=/[A-Za-z]/]',
      ':matches(JSXElement, JSXFragment) > JSXExpressionContainer > :matches(ConditionalExpression, LogicalExpression) > Literal[value=/[A-Za-z]/]',
      ':matches(JSXElement, JSXFragment) > JSXExpressionContainer > ConditionalExpression > TemplateLiteral > TemplateElement[value.raw=/[A-Za-z]/]',
      ':matches(JSXElement, JSXFragment) > JSXExpressionContainer > TemplateLiteral > TemplateElement[value.raw=/[A-Za-z]/]',
    ].join(', '),
    message: TEXT_MESSAGE,
  },
  {
    selector:
      // The value itself, a template, or a branch of a ternary or && in it; not call arguments
      // such as a message ID.
      [
        `${TEXT_ATTRIBUTE} > Literal[value=/[A-Za-z]/]`,
        `${TEXT_ATTRIBUTE} > JSXExpressionContainer > Literal[value=/[A-Za-z]/]`,
        `${TEXT_ATTRIBUTE} > JSXExpressionContainer > :matches(ConditionalExpression, LogicalExpression) > Literal[value=/[A-Za-z]/]`,
        `${TEXT_ATTRIBUTE} > JSXExpressionContainer > TemplateLiteral > TemplateElement[value.raw=/[A-Za-z]/]`,
      ].join(', '),
    message: 'User-facing attribute text belongs in the message catalogs (src/i18n): use intl.formatMessage.',
  },
];

const SRC_FOLDERS = [
  'api',
  'app',
  'components',
  'errors',
  'hooks',
  'i18n',
  'icons',
  'live',
  'mock',
  'pages',
  'session',
  'shell',
  'theme',
];
const MAY_IMPORT = {
  i18n: [],
  icons: [],
  errors: ['i18n'],
  api: ['errors'],
  live: ['api', 'errors'],
  hooks: ['api', 'errors', 'live'],
  session: ['api', 'errors', 'live', 'hooks', 'i18n'],
  theme: ['api', 'errors', 'live', 'hooks', 'session', 'i18n'],
  components: ['api', 'errors', 'hooks', 'i18n', 'icons', 'theme'],
  pages: ['api', 'components', 'errors', 'hooks', 'i18n', 'icons', 'live', 'session', 'theme'],
  shell: ['api', 'components', 'errors', 'hooks', 'i18n', 'icons', 'live', 'pages', 'session', 'theme'],
  app: ['api', 'components', 'errors', 'hooks', 'i18n', 'icons', 'live', 'pages', 'session', 'shell', 'theme'],
  mock: ['api'],
};
const GENERATED_ONLY = { errors: 'api' };
// The one test support file that reaches into the mock store (liveStreamTesting.ts is imported by tests only).
const LAYER_IGNORES = ['src/**/*.test.{ts,tsx}', 'src/test/**', 'src/pages/shared/liveStreamTesting.ts'];

// Every kind of thing the interface shows has one icon, chosen in src/components/EntityIcon.tsx
// (FEAT-105, web/design/components.md "Entity icons"). Its icons are imported nowhere else: not
// through src/icons/index.ts, not through a deep path, and not re-exported through another module.
const ENTITY_ICON_NAMES = [
  'SpeakerIcon',
  'SpeakerGroupIcon',
  'RoomIcon',
  'UserIcon',
  'UsersIcon',
  'LibraryIcon',
  'FolderIcon',
  'FileAudioIcon',
  'BluetoothIcon',
  // The symbols of rooms and speaker groups (ADR 0118): EntityIcon picks them from the room's or group's symbol.
  'BathIcon',
  'BedIcon',
  'BookIcon',
  'CarIcon',
  'CoffeeIcon',
  'CookingPotIcon',
  'DeskIcon',
  'DiningIcon',
  'DoorIcon',
  'DumbbellIcon',
  'FlameIcon',
  'GamepadIcon',
  'MusicIcon',
  'PlantIcon',
  'SofaIcon',
  'StairsDownIcon',
  'StairsUpIcon',
  'SunIcon',
  'ToolsIcon',
  'ToyBrickIcon',
  'TvIcon',
  'WashingMachineIcon',
  'WavesIcon',
];
const ENTITY_ICON_FILE = 'src/components/EntityIcon.tsx';
const ENTITY_ICON_PATTERN = {
  regex: String.raw`^(\./|(\.\./)+)icons(/|$)`,
  importNames: ENTITY_ICON_NAMES,
  message: 'Use <EntityIcon kind=…> (FEAT-105, web/design/components.md "Entity icons"), with entity={…} for a room\'s or group\'s symbol (ADR 0118).',
};

const layerPatterns = (folder, allowed) => {
  const patterns = SRC_FOLDERS.filter((other) => other !== folder && other !== GENERATED_ONLY[folder] && !allowed.includes(other)).map((other) => ({
    regex: String.raw`^(\.\./)+${other}(/|$)`,
    message: `src/${folder} may not import src/${other}: see the layering in web/eslint.config.js.`,
  }));
  if (GENERATED_ONLY[folder]) {
    const other = GENERATED_ONLY[folder];
    patterns.push({
      regex: String.raw`^(\.\./)+${other}(/(?!generated(/|$)).*)?$`,
      message: `src/${folder} may import only src/${other}/generated: see the layering in web/eslint.config.js.`,
    });
  }
  return patterns;
};

const layerBlocks = Object.entries(MAY_IMPORT).map(([folder, allowed]) => {
  const patterns = layerPatterns(folder, allowed);
  // no-restricted-imports does not see a dynamic import(): the same folders are refused by syntax.
  const dynamic = patterns.map(({ regex, message }) => ({
    selector: `ImportExpression > Literal.source[value=/${regex.replace(/\//g, '\\/')}/]`,
    message,
  }));
  const files = (ext) => [`src/${folder}/**/*.${ext}`];
  const restricted = folder === 'icons' ? patterns : [...patterns, ENTITY_ICON_PATTERN];
  const imports = { 'no-restricted-imports': ['error', { patterns: restricted }] };
  return [
    { files: files('ts'), ignores: LAYER_IGNORES, rules: { ...imports, 'no-restricted-syntax': ['error', ...dynamic] } },
    {
      files: files('tsx'),
      ignores: LAYER_IGNORES,
      // The text rules of the .tsx files stay in force (not in src/mock, which they never covered).
      rules: { ...imports, 'no-restricted-syntax': ['error', ...(folder === 'mock' ? [] : TEXT_RULES), ...dynamic] },
    },
  ];
}).flat();

export default tseslint.config(
  {
    ignores: [
      'dist/**',
      'dist-mock/**',
      'node_modules/**',
      'playwright-report/**',
      'test-results/**',
      'src/api/generated/**',
      'public/mockServiceWorker.js',
    ],
  },
  {
    files: ['scripts/**/*.mjs', '*.js'],
    extends: [js.configs.recommended],
    languageOptions: {
      ecmaVersion: 2024,
      sourceType: 'module',
      globals: globals.node,
    },
  },
  {
    files: ['vite.config.ts', 'vitest.config.ts', 'playwright.config.ts'],
    extends: [js.configs.recommended, ...tseslint.configs.recommended],
    languageOptions: {
      ecmaVersion: 2024,
      globals: globals.node,
    },
  },
  {
    files: ['e2e/**/*.ts'],
    extends: [js.configs.recommended, ...tseslint.configs.recommended],
    languageOptions: {
      ecmaVersion: 2024,
      globals: {
        ...globals.browser,
        ...globals.node,
      },
    },
  },
  {
    // The dev mock handle exists only in the mock project: a spec that reaches for it directly
    // would silently do nothing on the stack. Go through callMock (e2e/live.ts) or the driver.
    files: ['e2e/**/*.ts'],
    ignores: [
      'e2e/helpers.ts',
      'e2e/live.ts',
      'e2e/driver/mock.ts',
    ],
    rules: {
      'no-restricted-syntax': [
        'error',
        {
          selector: "MemberExpression[property.name='__MOTIF_MOCK__']",
          message: 'Use callMock (e2e/live.ts) or the driver; window.__MOTIF_MOCK__ is allowed only in e2e/helpers.ts, e2e/live.ts and e2e/driver/mock.ts.',
        },
        {
          selector: "MemberExpression[computed=true][property.value='__MOTIF_MOCK__']",
          message: 'Use callMock (e2e/live.ts) or the driver; window.__MOTIF_MOCK__ is allowed only in e2e/helpers.ts, e2e/live.ts and e2e/driver/mock.ts.',
        },
      ],
    },
  },
  {
    files: ['src/**/*.{ts,tsx}'],
    extends: [
      js.configs.recommended,
      ...tseslint.configs.recommended,
      reactHooks.configs.flat['recommended-latest'],
      jsxA11y.flatConfigs.recommended,
    ],
    languageOptions: {
      ecmaVersion: 2023,
      globals: globals.browser,
    },
  },
  {
    // User-facing text comes from the message catalogs (ADR 0056, D-165). An error since CV.22b: no
    // literal text in JSX; use formatMessage or <FormattedMessage>.
    files: ['src/**/*.tsx'],
    ignores: ['src/**/*.test.tsx', 'src/test/**', 'src/mock/**'],
    rules: {
      'no-restricted-syntax': ['error', ...TEXT_RULES],
    },
  },
  ...layerBlocks,
  {
    // The one module that may import the entity icons: the components layer rules without the icon pattern.
    files: [ENTITY_ICON_FILE],
    rules: { 'no-restricted-imports': ['error', { patterns: layerPatterns('components', MAY_IMPORT.components) }] },
  },
);
