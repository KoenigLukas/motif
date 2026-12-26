import { applyStoredAppearance } from './appearance';
import { applyStoredColorScheme } from './colorScheme';

// Imported first by main.tsx so a stored choice is on <html> before React renders (rule V7).
applyStoredAppearance();
applyStoredColorScheme();
