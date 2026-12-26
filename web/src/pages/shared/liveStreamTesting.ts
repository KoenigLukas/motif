import { waitFor } from '@testing-library/react';
import { expect } from 'vitest';
import type { ResourceType } from '../../live';
import type { MockStore } from '../../mock/store';

/**
 * Test helper: pushes change events through the mock event stream that the SessionProvider's own
 * LiveConnection and RereadScheduler consume (the real wiring, no injected seam).
 */
export function createStreamEmitter(store: MockStore) {
  return {
    /** Waits until the app's event stream is open on the mock. */
    async whenOpen(): Promise<void> {
      await waitFor(() => expect(store.getEventHub().openSessionIds().length).toBeGreaterThan(0));
    },
    changed(resourceType: ResourceType, resourceId?: string): void {
      store.getEventHub().emit({ type: 'resource_changed', resourceType, resourceId });
    },
    deleted(resourceType: ResourceType, resourceId?: string): void {
      store.getEventHub().emit({ type: 'resource_deleted', resourceType, resourceId });
    },
    /** Waits out the 2 s after the stream opened in which a server resync is not repeated (LU-7), then emits. */
    async resync(): Promise<void> {
      await new Promise((resolve) => setTimeout(resolve, 2100));
      store.getEventHub().emit({ type: 'resync' });
    },
  };
}
