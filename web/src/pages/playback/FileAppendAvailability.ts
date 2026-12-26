import { createContext } from 'react';

/**
 * How the queue learns whether Add files is drawn (the empty-list hint points to it, QU-7): the
 * queue provides the setter, the Add files component reports its button's presence.
 */
export const AddFilesAvailabilityContext = createContext<(shown: boolean) => void>(() => undefined);
