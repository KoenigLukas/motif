import { UUID_PATTERN } from '../api/ids';
import type { ChangeEvent } from '../api';

/** The contract's ChangeEvent payload (app-api.yaml, CON-APP-002). */
export type ChangeEventType = ChangeEvent['type'];
export type ResourceType = NonNullable<ChangeEvent['resourceType']>;

/** A frame the manager delivers to subscribers, with the SSE `id` it arrived under. */
export type LiveEvent =
  | {
      readonly type: 'resource_changed' | 'resource_deleted';
      readonly resourceType: ResourceType;
      readonly resourceId?: string;
      readonly id: string | undefined;
    }
  | {
      readonly type: 'resync';
      /**
       * `server` for a `resync` frame; `missing_resource_type` for a `resource_*` frame
       * without `resourceType`, which is treated as `resync` (E11).
       */
      readonly origin: 'server' | 'missing_resource_type';
      readonly id: string | undefined;
    }
  | { readonly type: 'signed_out'; readonly id: string | undefined };

const EVENT_TYPES: ReadonlySet<string> = new Set<ChangeEventType>([
  'resource_changed',
  'resource_deleted',
  'resync',
  'signed_out',
]);

const RESOURCE_TYPES: ReadonlySet<string> = new Set<ResourceType>([
  'speaker',
  'pendingSpeaker',
  'room',
  'roomPlan',
  'floor',
  'speakerGroup',
  'playbackSession',
  'queue',
  'user',
  'userGroup',
  'invitation',
  'library',
  'rights',
]);

/**
 * Decodes one frame's `data` into a LiveEvent, or returns null when the frame is not
 * understood (E11: invalid JSON, unknown `type` or `resourceType`, `resourceId` not an ID).
 */
export function decodeChangeEvent(data: string, id: string | undefined): LiveEvent | null {
  let parsed: unknown;
  try {
    parsed = JSON.parse(data);
  } catch {
    return null;
  }
  if (typeof parsed !== 'object' || parsed === null || Array.isArray(parsed)) {
    return null;
  }
  const record = parsed as Record<string, unknown>;
  const type = record.type;
  if (typeof type !== 'string' || !EVENT_TYPES.has(type)) {
    return null;
  }
  if (type === 'signed_out') {
    return { type, id };
  }
  if (type === 'resync') {
    return { type, origin: 'server', id };
  }
  const resourceType = record.resourceType;
  if (resourceType === undefined) {
    return { type: 'resync', origin: 'missing_resource_type', id };
  }
  if (typeof resourceType !== 'string' || !RESOURCE_TYPES.has(resourceType)) {
    return null;
  }
  const resourceId = record.resourceId;
  if (resourceId !== undefined && (typeof resourceId !== 'string' || !UUID_PATTERN.test(resourceId))) {
    return null;
  }
  return {
    type: type as 'resource_changed' | 'resource_deleted',
    resourceType: resourceType as ResourceType,
    ...(resourceId !== undefined ? { resourceId } : {}),
    id,
  };
}
