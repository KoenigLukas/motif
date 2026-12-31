import { startTransition, useState } from 'react';
import { SearchField, type SearchFieldProps } from './SearchField';

/**
 * A search field that filters a long list. A letter shows at once; `onChange` comes as a transition, so the list is
 * drawn after it, and a list for letters typed over meanwhile not at all. `value` is only the text it begins with:
 * give it another `key` to begin anew. `onTyped` comes with the letter, for what must not be lost when the page changes
 * before the list is drawn.
 */
export function FilterField({ value, onChange, onTyped, ...props }: SearchFieldProps & Required<Pick<SearchFieldProps, 'value' | 'onChange'>> & { onTyped?: (value: string) => void }) {
  const [text, setText] = useState(value);
  return (
    <SearchField
      {...props}
      value={text}
      onChange={(next) => {
        setText(next);
        onTyped?.(next);
        startTransition(() => onChange(next));
      }}
    />
  );
}
