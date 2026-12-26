import { expect, request as playwrightRequest, type APIRequestContext } from '@playwright/test';
import type { components } from '../../src/api/generated/app-api';
import type { NodeOutput, NodeSessionView, PendingNode, SimFault, TestNode, TestSpeaker } from './types';

type Schemas = components['schemas'];

const API = '/api/v1';

function requiredEnv(name: string): string {
  const value = process.env[name];
  if (!value) {
    throw new Error(`${name} is not set. Start the stack and use the integration service (docs/integration.md).`);
  }
  return value;
}

interface SimState {
  simId: string;
  identity: string;
  online: boolean;
  outputs: NodeOutput[];
  pairingCode?: { code: string; expiresAt: string } | null;
}

/**
 * The node-sim control interface (contracts/node-sim.md, "How tests control it") over HTTP.
 * Only ever touches nodes this instance created.
 */
export class SimControl {
  private readonly base = requiredEnv('MOTIF_INTEGRATION_SIM_URL');

  private async call<T>(method: 'GET' | 'POST' | 'PUT', path: string, data?: unknown): Promise<T> {
    const api: APIRequestContext = await playwrightRequest.newContext();
    try {
      const response = await api.fetch(`${this.base}/sim/v1${path}`, { method, data });
      expect(response.ok(), `node-sim ${method} ${path}: ${response.status()}`).toBe(true);
      return (await response.json()) as T;
    } finally {
      await api.dispose();
    }
  }

  /** Nodes this instance created; only these are ever deleted. */
  private readonly created: string[] = [];

  /** Deletes the nodes this instance created, so they stop calling the server (every node calls it each second). */
  async dispose(): Promise<void> {
    const api: APIRequestContext = await playwrightRequest.newContext();
    try {
      for (const simId of this.created) {
        await api.delete(`${this.base}/sim/v1/nodes/${simId}`);
      }
    } finally {
      await api.dispose();
    }
  }

  private state(node: TestNode): Promise<SimState> {
    return this.call<SimState>('GET', `/nodes/${node.simId}`);
  }

  async createNode(options?: { outputs?: NodeOutput[]; bluetooth?: boolean }): Promise<TestNode> {
    const body = {
      ...(options?.outputs ? { outputs: options.outputs } : {}),
      ...(options?.bluetooth ? { bluetooth: true } : {}),
    };
    const state = await this.call<SimState>('POST', '/nodes', body);
    this.created.push(state.simId);
    return { simId: state.simId, identity: state.identity, outputs: state.outputs };
  }

  /** Waits for the node to show a pairing code, then returns it as the node shows it. */
  async pairingCode(node: TestNode): Promise<string> {
    let code = '';
    await expect
      .poll(
        async () => {
          code = (await this.state(node)).pairingCode?.code ?? '';
          return code;
        },
        { message: 'the node shows a pairing code', timeout: 30_000 },
      )
      .not.toBe('');
    return code;
  }

  async fingerprint(node: TestNode): Promise<string> {
    return (await this.state(node)).identity;
  }

  async lifecycle(node: TestNode, action: 'offline' | 'online' | 'restart'): Promise<void> {
    await this.call('POST', `/nodes/${node.simId}/lifecycle`, { action });
  }

  async setFault(node: TestNode, operationId: string, fault: SimFault): Promise<void> {
    await this.call('PUT', `/nodes/${node.simId}/faults/${operationId}`, fault);
  }

  /** Emits one session event of the node's current session (contracts/node-sim.md, "Emit event"). */
  async emitEvent(
    node: TestNode,
    type: string,
    extra: {
      comparisonCode?: string;
      attemptId?: string;
      outcome?: string;
      title?: string;
      artist?: string;
      trackId?: string;
      playback?: { state: 'playing' | 'paused'; controls: readonly string[] };
      phone?: { phoneId: string; name?: string };
    } = {},
  ): Promise<{ status: number; attemptId?: string; comparisonCode?: string }> {
    let result = { status: 0 } as { status: number; attemptId?: string; comparisonCode?: string };
    // Right after a start the node has not yet heard its first authority grant, so the server
    // fences the event as `409 stale_incarnation`; it lands once the node's view has caught up.
    await expect
      .poll(
        async () => {
          result = await this.call('POST', `/nodes/${node.simId}/events`, { type, ...extra });
          return result.status;
        },
        { message: `node-sim event ${type} is accepted by the server`, timeout: 10_000, intervals: [250, 500, 1000] },
      )
      .toBe(204);
    return result;
  }

  /** The remembered phones the server named in the node's current prepare (FR-AUDIO-024). */
  async capturePhones(node: TestNode): Promise<{ known: string[]; starter: string[] } | undefined> {
    const state = await this.call<{
      localSession: { capture?: { phones?: { known: string[]; starter: string[] } } } | null;
    }>('GET', `/nodes/${node.simId}`);
    return state.localSession?.capture?.phones;
  }

  /** Whether the simulated phone does what a control tells it ("Set phone"). */
  async setPhone(node: TestNode, mode: 'obey' | 'silent'): Promise<void> {
    await this.call('PUT', `/nodes/${node.simId}/phone`, { mode });
  }

  /**
   * The node sends a cover for the song `trackId` (default: the last one it sent) and reports what
   * the server answered ("Upload cover"). The pictures are node-sim's own 8 x 8 ones.
   */
  uploadCover(
    node: TestNode,
    cover: { picture: 'jpeg' | 'png' | 'gif' | 'too_large'; trackId?: string },
  ): Promise<{ trackId: string; status: number; code?: string }> {
    return this.call('POST', `/nodes/${node.simId}/cover`, cover);
  }

  /** The node's session and received calls, for assertions about what reached the node. */
  async nodeSession(node: TestNode): Promise<NodeSessionView> {
    const state = await this.call<{
      localSession: {
        sessionId: string;
        state: string;
        role: string;
        muted: boolean;
        pendingPairing?: { attemptId: string; comparisonCode: string; result?: 'accepted' | 'declined' | 'ended' | 'replaced' | '' };
      } | null;
      receivedCalls: { operation: string; status: number }[];
    }>('GET', `/nodes/${node.simId}`);
    const local = state.localSession;
    return {
      session: local && {
        sessionId: local.sessionId,
        state: local.state,
        role: local.role,
        muted: local.muted,
        pairing: local.pendingPairing && {
          attemptId: local.pendingPairing.attemptId,
          code: local.pendingPairing.comparisonCode,
          result: local.pendingPairing.result,
        },
      },
      received: (state.receivedCalls ?? []).map((call) => ({ operation: call.operation, status: call.status })),
    };
  }

  async submitLog(node: TestNode, text: string): Promise<void> {
    await this.call('POST', `/nodes/${node.simId}/logs`, { text });
  }
}

/** The App API side of the node methods: finds the pending row of a node and adopts it. */
export async function findPending(
  apiOf: () => Promise<APIRequestContext>,
  node: TestNode,
): Promise<PendingNode> {
  let found: Schemas['PendingSpeaker'] | undefined;
  await expect
    .poll(
      async () => {
        const response = await (await apiOf()).get(`${API}/pending-speakers`);
        expect(response.status(), 'listPendingSpeakers').toBe(200);
        const { items } = (await response.json()) as { items: Schemas['PendingSpeaker'][] };
        found = items.find((item) => item.nodeIdentity === node.identity);
        return found?.pairingCodeExpiresAt ? found.id : '';
      },
      { message: 'the node is listed as pending with a pairing code', timeout: 30_000 },
    )
    .not.toBe('');
  if (!found) {
    throw new Error('unreachable');
  }
  return { id: found.id, placeholderName: found.placeholderName };
}

export async function adoptPending(
  apiOf: () => Promise<APIRequestContext>,
  node: TestNode,
  pending: PendingNode,
  code: string,
  options: { name: string; roomId?: string },
): Promise<TestSpeaker> {
  const response = await (await apiOf()).post(`${API}/pending-speakers/${pending.id}/adopt`, {
    data: { pairingCode: code, name: options.name, ...(options.roomId ? { roomId: options.roomId } : {}) },
  });
  expect(response.status(), 'adoptSpeaker').toBe(200);
  return { id: ((await response.json()) as Schemas['Speaker']).id, name: options.name, node };
}

/**
 * Polls getSpeaker until the online state is `online`. `apiOf` is asked for a context on every
 * poll, so a caller that signs in again after a 401 (access lifetime, five-session cap) keeps
 * polling with a valid session.
 */
export async function waitSpeakerOnline(
  apiOf: () => Promise<APIRequestContext>,
  speaker: TestSpeaker,
  online: boolean,
  timeout = 30_000,
): Promise<void> {
  await expect
    .poll(
      async () => {
        const response = await (await apiOf()).get(`${API}/speakers/${speaker.id}`);
        expect(response.status(), 'getSpeaker').toBe(200);
        return ((await response.json()) as Schemas['Speaker']).online;
      },
      { message: `speaker ${speaker.name} becomes ${online ? 'online' : 'offline'}`, timeout },
    )
    .toBe(online);
}
