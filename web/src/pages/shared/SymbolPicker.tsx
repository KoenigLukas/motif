import { useRef } from 'react';
import { useIntl } from 'react-intl';
import { Label, Radio, RadioGroup, Text } from 'react-aria-components';
import { ENTITY_SYMBOLS, isEntitySymbol, suggestSymbol, type EntitySymbol, type SymbolKind } from '../../api';
import { Button, EntityIcon } from '../../components';
import { useFocusRequest } from '../../hooks/useFocusRequest';
import { AlertErrorIcon } from '../../icons';
import type { MessageId } from '../../i18n';
import styles from './SymbolPicker.module.css';

export interface SymbolPickerProps {
  readonly kind: SymbolKind | 'library';
  /** The name as typed: the suggestion follows it live while nothing is chosen. */
  readonly name: string;
  /** The chosen symbol; null while the name's suggestion is shown. */
  readonly value: EntitySymbol | null;
  readonly onChange: (value: EntitySymbol | null) => void;
  readonly isDisabled?: boolean;
  /** The server's refusal of the chosen symbol; marks the group invalid and is linked to it. */
  readonly error?: string | undefined;
}

// The translated name of each symbol ("Cooking pot", "Kochtopf"); a new contract key without one fails the type check.
const SYMBOL_NAMES: Record<EntitySymbol, MessageId> = {
  house: 'common.symbol.name.house',
  sofa: 'common.symbol.name.sofa',
  bed: 'common.symbol.name.bed',
  cooking_pot: 'common.symbol.name.cooking_pot',
  dining: 'common.symbol.name.dining',
  bath: 'common.symbol.name.bath',
  desk: 'common.symbol.name.desk',
  plant: 'common.symbol.name.plant',
  sun: 'common.symbol.name.sun',
  stairs_down: 'common.symbol.name.stairs_down',
  stairs_up: 'common.symbol.name.stairs_up',
  car: 'common.symbol.name.car',
  tools: 'common.symbol.name.tools',
  dumbbell: 'common.symbol.name.dumbbell',
  book: 'common.symbol.name.book',
  tv: 'common.symbol.name.tv',
  gamepad: 'common.symbol.name.gamepad',
  toy_brick: 'common.symbol.name.toy_brick',
  washing_machine: 'common.symbol.name.washing_machine',
  door: 'common.symbol.name.door',
  flame: 'common.symbol.name.flame',
  waves: 'common.symbol.name.waves',
  coffee: 'common.symbol.name.coffee',
  music: 'common.symbol.name.music',
};

function useSymbolName(): (symbol: EntitySymbol) => string {
  const intl = useIntl();
  return (symbol) => intl.formatMessage({ id: SYMBOL_NAMES[symbol] });
}

/**
 * The symbol of a room, speaker group or library in its create and edit dialogs (ADR 0118): a labelled radio
 * group of the 24 symbols in a grid of 44 px targets (arrow keys move the choice). While nothing is
 * chosen it marks the symbol the name suggests, live as the name is typed, and says so; "Use the
 * suggestion" goes back to it after a choice. A library has no suggestion: without a symbol it shows its covers.
 */
export function SymbolPicker({ kind, name, value, onChange, isDisabled = false, error }: SymbolPickerProps) {
  const intl = useIntl();
  const symbolName = useSymbolName();
  const suggestion = kind === 'library' ? null : suggestSymbol(name, kind);
  const gridRef = useRef<HTMLDivElement>(null);
  const requestFocus = useFocusRequest();
  // Back to the suggestion: the button goes away, so focus moves to the suggested symbol (else the first).
  const backToSuggestion = () => {
    onChange(null);
    requestFocus(
      () =>
        gridRef.current?.querySelector<HTMLInputElement>(`input[value="${suggestion ?? ENTITY_SYMBOLS[0]}"]`) ?? null,
    );
  };
  let status: string;
  if (value !== null) {
    status = intl.formatMessage({ id: 'common.symbol.chosen' }, { symbol: symbolName(value) });
  } else if (suggestion !== null) {
    status = intl.formatMessage({ id: 'common.symbol.suggested' }, { symbol: symbolName(suggestion) });
  } else {
    status = intl.formatMessage({ id: 'common.symbol.noSuggestion' }, { kind });
  }
  return (
    <div className={styles.picker}>
      <RadioGroup
        value={value}
        onChange={(next) => onChange(isEntitySymbol(next) ? next : null)}
        isDisabled={isDisabled}
        isInvalid={Boolean(error)}
        orientation="horizontal"
        className={styles.group}
      >
        <Label className={styles.label}>{intl.formatMessage({ id: 'common.symbol.label' })}</Label>
        <div ref={gridRef} className={styles.grid}>
          {ENTITY_SYMBOLS.map((symbol) => (
            <Radio
              key={symbol}
              value={symbol}
              aria-label={symbolName(symbol)}
              className={styles.tile}
              data-suggested={(value === null && symbol === suggestion) || undefined}
            >
              <span title={symbolName(symbol)} className={styles.glyph}>
                <EntityIcon kind={kind} entity={{ name: '', symbol }} />
              </span>
            </Radio>
          ))}
        </div>
        <Text slot="description" className={styles.status} aria-live="polite">
          {status}
        </Text>
        {error ? (
          <Text slot="errorMessage" className={styles.error} role="alert">
            <AlertErrorIcon size="sm" className={styles.errorIcon} />
            <span>{error}</span>
          </Text>
        ) : null}
      </RadioGroup>
      {value !== null ? (
        <div>
          <Button type="button" variant="secondary" isDisabled={isDisabled} onPress={backToSuggestion}>
            {intl.formatMessage({ id: kind === 'library' ? 'common.symbol.none' : 'common.symbol.useSuggestion' })}
          </Button>
        </div>
      ) : null}
    </div>
  );
}
