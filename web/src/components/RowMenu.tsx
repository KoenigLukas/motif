import { Fragment, useEffect, useRef, type ReactNode } from 'react';
import {
  Button as RacButton,
  Menu,
  MenuItem,
  MenuTrigger,
  Popover,
  Separator,
  Text,
} from 'react-aria-components';
import { Button } from './Button';
import { EllipsisVerticalIcon } from '../icons/queue';
import { joinClasses } from './classNames';
import styles from './RowMenu.module.css';
import overlay from './Overlay.module.css';

export interface RowMenuItem {
  /** The key passed to `onAction`. */
  id: string;
  /** The item's visible name. */
  label: string;
  /** A second line under the label, for example why the item is disabled ("Already first."). */
  description?: string;
  isDisabled?: boolean;
  /** Drawn before the label; pass it `aria-hidden` (the label names the item). */
  icon?: ReactNode;
  /** Drawn in the danger colour (destructive items come last, after a separator). */
  destructive?: boolean;
  /** A separator line is drawn before this item. */
  separatorBefore?: boolean;
}

export interface RowMenuProps {
  /** Accessible name of the trigger button and of the menu ("More actions for Album"). */
  label: string;
  items: readonly RowMenuItem[];
  onAction: (id: string) => void;
  /** The menu opens (true) or closes (false). */
  onOpenChange?: (open: boolean) => void;
  isDisabled?: boolean;
  /** The trigger's icon; a vertical ellipsis by default. */
  icon?: ReactNode;
  /** A button that shows its name after the icon, instead of the quiet round one. */
  isWorded?: boolean;
  /** `data-*` attributes for the trigger button, for example to find it again. */
  triggerProps?: Readonly<Record<`data-${string}`, string | boolean | undefined>>;
  /** Where the menu opens against the trigger; `bottom end` by default (it flips when there is no room). */
  placement?: 'bottom end' | 'top start';
}

/**
 * The "⋯" overflow menu of one list row (components.md "Row menu"): a quiet 44 px icon
 * button and a menu of the row's other actions. After the menu closes without an action (Escape,
 * outside press), focus returns to the button (queue QU-9); after an action the action decides.
 */
export function RowMenu({
  label,
  items,
  onAction,
  onOpenChange,
  isDisabled = false,
  icon,
  isWorded = false,
  triggerProps,
  placement = 'bottom end',
}: RowMenuProps) {
  const buttonRef = useRef<HTMLButtonElement>(null);
  const acted = useRef(false);
  const stopWatch = useRef<(() => void) | null>(null);
  useEffect(() => () => stopWatch.current?.(), []);

  /**
   * Focus goes back to the button. Inside a grid (the queue's GridList), the grid moves focus that
   * re-enters it from the popover onto the row (one tab stop), so a focus landing on this row
   * shortly after the close is sent on to the button. Outside a grid the button simply gets focus.
   */
  const returnFocus = () => {
    stopWatch.current?.();
    const button = buttonRef.current;
    if (!button) return;
    const row = button.closest('[role="row"]');
    const onFocusIn = (event: FocusEvent) => {
      if (row && event.target === row) {
        stop();
        button.focus();
      }
    };
    const check = window.setTimeout(() => {
      if ((row && document.activeElement === row) || document.activeElement === document.body) button.focus();
    }, 0);
    const timer = window.setTimeout(() => stop(), 300);
    function stop() {
      document.removeEventListener('focusin', onFocusIn);
      window.clearTimeout(check);
      window.clearTimeout(timer);
      stopWatch.current = null;
    }
    document.addEventListener('focusin', onFocusIn);
    stopWatch.current = stop;
  };

  return (
    <MenuTrigger
      onOpenChange={(open) => {
        onOpenChange?.(open);
        if (open) {
          acted.current = false;
        } else if (!acted.current) {
          returnFocus();
        }
      }}
    >
      {isWorded ? (
        <Button ref={buttonRef} {...triggerProps} variant="secondary" isDisabled={isDisabled}>
          {icon}
          {label}
        </Button>
      ) : (
        <RacButton ref={buttonRef} {...triggerProps} aria-label={label} className={styles.trigger} isDisabled={isDisabled}>
          {icon ?? <EllipsisVerticalIcon size="md" />}
        </RacButton>
      )}
      <Popover className={joinClasses(overlay.menu, styles.popover)} placement={placement}>
        <Menu
          className={styles.menuList}
          aria-label={label}
          disabledKeys={items.filter((item) => item.isDisabled).map((item) => item.id)}
          onAction={(key) => {
            const item = items.find((entry) => entry.id === key);
            if (!item) return;
            acted.current = true;
            onAction(item.id);
          }}
        >
          {items.map((item) => (
            <Fragment key={item.id}>
              {item.separatorBefore ? <Separator className={styles.separator} /> : null}
              <MenuItem
                id={item.id}
                className={joinClasses(
                  overlay.menuItem,
                  styles.menuItem,
                  item.destructive && overlay.menuItemDestructive,
                )}
                textValue={item.label}
              >
                {item.icon}
                {/* The reason is part of the item's name: axe asks for all visible words in it (WCAG 2.5.3). */}
                <Text slot="label" className={styles.menuItemText}>
                  <span>{item.label}</span>
                  {item.description ? (
                    <>
                      {' '}
                      <span className={styles.reason}>{item.description}</span>
                    </>
                  ) : null}
                </Text>
              </MenuItem>
            </Fragment>
          ))}
        </Menu>
      </Popover>
    </MenuTrigger>
  );
}
