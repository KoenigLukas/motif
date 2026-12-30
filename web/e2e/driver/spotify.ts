import { expect, request as playwrightRequest, type APIResponse } from '@playwright/test';
import type { FakeSpotify, FakeSpotifyDevice } from './types';

/**
 * The phones of the stack's fake Spotify (server/docs/internals/tooling.md, "Fake Spotify"), reached through
 * stack control. A device is found by the name of its speaker or room.
 */
export class StackFakeSpotify implements FakeSpotify {
  constructor(private readonly controlUrl: string) {}

  private async call<T>(method: 'GET' | 'POST', path: string, data?: unknown): Promise<T> {
    const api = await playwrightRequest.newContext();
    try {
      const response: APIResponse = await api.fetch(`${this.controlUrl}/spotify${path}`, { method, data });
      const text = await response.text();
      expect(response.ok(), `fake Spotify ${method} ${path}: ${response.status()} ${text}`).toBe(true);
      return JSON.parse(text) as T;
    } finally {
      await api.dispose();
    }
  }

  async device(name: string): Promise<FakeSpotifyDevice | undefined> {
    const devices = await this.call<FakeSpotifyDevice[]>('GET', '/devices');
    return devices.find((device) => device.name === name);
  }

  async connect(name: string, account: 'A' | 'B'): Promise<void> {
    await this.call('POST', `/devices/${encodeURIComponent(name)}/connect`, { account });
  }

  async play(name: string): Promise<void> {
    await this.call('POST', `/devices/${encodeURIComponent(name)}/play`);
  }
}
