import { http, HttpResponse, type HttpHandler } from 'msw';
import type { Schemas } from '../../api';
import {
  abortedAfterDelay,
  createErrorResponse,
  emptyNoContent,
  guard,
  isUuid,
  readJsonObject,
  type RoomParams,
  type RouteContext,
  type SpeakerParams,
  unknownFieldProblems,
  validationFailed,
} from './common';

const KEY_PATTERN = /^[!-~]+$/;

/**
 * getSpotifySettings, setSpotifyKey, deleteSpotifyKey, setSpeakerSpotifyVisibility and setRoomSpotifyVisibility
 * (FR-AUDIO-004), against `store.spotify`. The key is checked and dropped: nothing stores, returns or logs it.
 */
export function createSpotifyRoutes(ctx: RouteContext): HttpHandler[] {
  const { store, endpoint } = ctx;

  /** Administrator only; `404` for a change on a server without the experiment. */
  async function change(request: Request) {
    const result = guard(ctx, request, { admin: true });
    if ('response' in result) {
      return result.response;
    }
    if (await abortedAfterDelay(store, request)) {
      return HttpResponse.error();
    }
    return store.spotify.enabled ? null : createErrorResponse('not_found');
  }

  async function setVisibility(request: Request, kind: 'speaker' | 'room', id: string) {
    const refusal = await change(request);
    if (refusal) {
      return refusal;
    }
    const json = await readJsonObject(request);
    if ('response' in json) {
      return json.response;
    }
    const problems = unknownFieldProblems(json.body, ['visible']);
    const { visible } = json.body;
    if (typeof visible !== 'boolean') {
      problems.push({ field: '/visible', problem: 'required' });
    }
    if (!isUuid(id)) {
      return createErrorResponse('invalid_request');
    }
    if (problems.length > 0) {
      return validationFailed(problems);
    }
    const exists = kind === 'speaker' ? store.findSpeaker(id) : store.permissions.findRoom(id);
    if (!exists) {
      return createErrorResponse('not_found');
    }
    store.spotify.setVisible({ kind, id }, visible === true);
    return HttpResponse.json<Schemas['SpotifyVisibility']>({ visible: visible === true });
  }

  return [
    http.get(endpoint('/spotify'), async ({ request }) => {
      const result = guard(ctx, request, { admin: true });
      if ('response' in result) {
        return result.response;
      }
      if (await abortedAfterDelay(store, request)) {
        return HttpResponse.error();
      }
      return HttpResponse.json(store.spotify.settings());
    }),

    http.put(endpoint('/spotify/key'), async ({ request }) => {
      const refusal = await change(request);
      if (refusal) {
        return refusal;
      }
      const json = await readJsonObject(request);
      if ('response' in json) {
        return json.response;
      }
      const problems = unknownFieldProblems(json.body, ['key', 'acceptTerms']);
      const { key, acceptTerms } = json.body;
      if (typeof key !== 'string' || key.length > 4096 || !KEY_PATTERN.test(key)) {
        problems.push({ field: '/key', problem: 'invalid_format' });
      }
      if (acceptTerms !== true) {
        problems.push({ field: '/acceptTerms', problem: 'required' });
      }
      if (problems.length > 0) {
        return validationFailed(problems);
      }
      store.spotify.setKey();
      return HttpResponse.json(store.spotify.settings());
    }),

    http.delete(endpoint('/spotify/key'), async ({ request }) => {
      const refusal = await change(request);
      if (refusal) {
        return refusal;
      }
      store.spotify.removeKey();
      return emptyNoContent();
    }),

    http.put<SpeakerParams>(endpoint('/speakers/:speakerId/spotify-visibility'), ({ request, params }) =>
      setVisibility(request, 'speaker', params.speakerId),
    ),
    http.put<RoomParams>(endpoint('/rooms/:roomId/spotify-visibility'), ({ request, params }) =>
      setVisibility(request, 'room', params.roomId),
    ),
  ];
}
