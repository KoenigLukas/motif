import type { MessageId } from './catalogs/en';

// Typed message IDs: `formatMessage({ id })` and `<FormattedMessage id>` accept only keys of the
// English catalog, so an unknown key is a type error (ADR 0056).
declare global {
  // eslint-disable-next-line @typescript-eslint/no-namespace -- react-intl's documented augmentation point
  namespace FormatjsIntl {
    interface Message {
      ids: MessageId;
    }
  }
}

export {};
