import { Icon, type NamedIconProps } from './Icon';

/** Lucide: grip-vertical (the drag handle of a queue row) */
export function GripVerticalIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="grip-vertical" {...props}>
      <circle cx="9" cy="12" r="1" />
      <circle cx="9" cy="5" r="1" />
      <circle cx="9" cy="19" r="1" />
      <circle cx="15" cy="12" r="1" />
      <circle cx="15" cy="5" r="1" />
      <circle cx="15" cy="19" r="1" />
    </Icon>
  );
}

/** Lucide: ellipsis-vertical (the actions menu button of a row) */
export function EllipsisVerticalIcon(props: NamedIconProps) {
  return (
    <Icon data-icon="ellipsis-vertical" {...props}>
      <circle cx="12" cy="12" r="1" />
      <circle cx="12" cy="5" r="1" />
      <circle cx="12" cy="19" r="1" />
    </Icon>
  );
}
