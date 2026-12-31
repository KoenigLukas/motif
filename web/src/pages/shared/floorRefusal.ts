import type { NormalizedApiError } from '../../errors';

/** The server refused the floor of a room: it was deleted meanwhile. */
export const isFloorRefusal = (error: NormalizedApiError) =>
  error.code === 'validation_failed' && (error.details.fields?.some(({ field }) => field === '/floorId') ?? false);
