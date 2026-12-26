import { isValidElement, type ReactElement } from 'react';
import { Button } from './Button';
import { Link } from './Link';

export type PrimaryAction =
  | { label: string; href: string }
  | { label: string; onPress: () => void };

export function renderPrimaryAction(action: PrimaryAction | ReactElement | undefined) {
  if (!action) {
    return null;
  }
  if (isValidElement(action)) {
    return action;
  }
  if ('href' in action) {
    return (
      <Link variant="primaryButton" href={action.href}>
        {action.label}
      </Link>
    );
  }
  return (
    <Button variant="primary" onPress={action.onPress}>
      {action.label}
    </Button>
  );
}
