import { renderHook, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { isHomeHost, useSetupPage } from './useSetupPage';

const answer = (type: string, status = 200) => new Response(null, { status, headers: { 'Content-Type': type } });

describe('useSetupPage', () => {
  afterEach(() => vi.unstubAllGlobals());

  // Verifies: NFR-SEC-008 (the certificate vouches for home addresses only, so only they lead to the setup page)
  it.each([
    ['motif.local', true],
    ['music.home.arpa', true],
    ['localhost', true],
    ['10.0.0.4', true],
    ['172.31.0.1', true],
    ['192.168.0.245', true],
    ['[fd00::1]', true],
    ['[fe80::1]', true],
    ['172.32.0.1', false],
    ['192.169.0.1', false],
    ['[2001:db8::1]', false],
    ['music.example.org', false],
    ['mylocal', false],
    ['10.example.org', false],
  ])('takes %s for a home address: %s', (hostname, home) => {
    expect(isHomeHost(hostname)).toBe(home);
  });

  // Verifies: NFR-SEC-008 (a server with a certificate from elsewhere has no setup page and none is offered)
  it.each([
    ['the certificate', () => Promise.resolve(answer('application/x-x509-ca-cert')), true],
    ['the page of the app', () => Promise.resolve(answer('text/html; charset=utf-8')), false],
    ['an error', () => Promise.resolve(answer('application/x-x509-ca-cert', 503)), false],
    ['no answer', () => Promise.reject(new TypeError('offline')), false],
  ])('offers the setup page after %s: %s', async (_name, respond, offered) => {
    const request = vi.fn(respond);
    vi.stubGlobal('fetch', request);
    const { result } = renderHook(() => useSetupPage());
    await waitFor(() => expect(request).toHaveBeenCalledOnce());
    await Promise.resolve();
    await waitFor(() => expect(result.current).toBe(offered));
  });
});
