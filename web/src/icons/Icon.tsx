import type { ReactNode, SVGProps } from 'react';
import styles from './Icon.module.css';

export type IconSize = 'sm' | 'md' | 'lg';

const ICON_PIXELS: Record<IconSize, number> = {
  sm: 16,
  md: 24,
  lg: 48,
};

export interface IconProps extends Omit<SVGProps<SVGSVGElement>, 'width' | 'height'> {
  size?: IconSize;
  children?: ReactNode;
}

export type NamedIconProps = Omit<IconProps, 'children'>;

export function Icon({
  size = 'md',
  className,
  fill = 'none',
  stroke = 'currentColor',
  strokeWidth = 2,
  strokeLinecap = 'round',
  strokeLinejoin = 'round',
  viewBox = '0 0 24 24',
  focusable = 'false',
  'aria-hidden': ariaHidden,
  'aria-label': ariaLabel,
  'aria-labelledby': ariaLabelledBy,
  children,
  ...rest
}: IconProps) {
  const px = ICON_PIXELS[size];
  const isDecorative = ariaHidden ?? (ariaLabel || ariaLabelledBy ? undefined : true);
  const classes = [styles.icon, styles[size], className].filter(Boolean).join(' ');

  return (
    <svg
      xmlns="http://www.w3.org/2000/svg"
      width={px}
      height={px}
      viewBox={viewBox}
      fill={fill}
      stroke={stroke}
      strokeWidth={strokeWidth}
      strokeLinecap={strokeLinecap}
      strokeLinejoin={strokeLinejoin}
      focusable={focusable}
      aria-hidden={isDecorative}
      aria-label={ariaLabel}
      aria-labelledby={ariaLabelledBy}
      className={classes}
      {...rest}
    >
      {children}
    </svg>
  );
}
