import { http, HttpResponse, type HttpHandler } from 'msw';
import type { ErrorResponse } from '../../api';
import { createErrorResponse, guard, isUuid, type RouteContext } from './common';

interface CoverParams {
  libraryId: string;
  itemId: string;
}

const ITEM_ID_PATTERN = /^[A-Za-z0-9_-]{1,1280}$/;

/** Whether an `If-None-Match` header names the ETag (a list, `*` and weak validators included). */
function matches(header: string | null, etag: string): boolean {
  if (header === null) {
    return false;
  }
  return header
    .split(',')
    .map((part) => part.trim().replace(/^W\//, ''))
    .some((part) => part === '*' || part === etag);
}

/**
 * A cover's answer as the contract lists it (`getLibraryCover`, `getSessionCover`): the bytes with
 * ETag, private cache and nosniff headers, or `304` for a matching `If-None-Match`.
 */
export function coverResponse(
  request: Request,
  cover: { readonly mime: string; readonly bytes: Uint8Array; readonly etag: string },
): HttpResponse<ArrayBuffer> {
  const headers = {
    ETag: cover.etag,
    'Cache-Control': 'private, max-age=300',
    'X-Content-Type-Options': 'nosniff',
  };
  if (matches(request.headers.get('If-None-Match'), cover.etag)) {
    return new HttpResponse<ArrayBuffer>(null, { status: 304, headers });
  }
  const body = new ArrayBuffer(cover.bytes.length);
  new Uint8Array(body).set(cover.bytes);
  return new HttpResponse(body, { status: 200, headers: { ...headers, 'Content-Type': cover.mime } });
}

/**
 * getLibraryCover (FEAT-021.20, FR-AUDIO-021, ADR 0064). Check order as the other library routes:
 * path IDs and `size` (`400`), effective Use on the library (`404`, an unknown library reads alike,
 * FR-PERM-004), the library's state (`409 library_unavailable`, as browsing), then the item (`404`
 * unless it is a folder image or an audio file with an embedded picture). The answer carries the
 * headers the contract lists; a matching `If-None-Match` answers `304`.
 */
export function createLibraryCoverRoutes(ctx: RouteContext): HttpHandler[] {
  const { store, endpoint } = ctx;
  return [
    http.get<CoverParams, never, ArrayBuffer | ErrorResponse>(
      endpoint('/libraries/:libraryId/covers/:itemId'),
      ({ request, params }) => {
        const guarded = guard(ctx, request);
        if ('response' in guarded) {
          return guarded.response;
        }
        const size = new URL(request.url).searchParams.get('size');
        if (!isUuid(params.libraryId) || !ITEM_ID_PATTERN.test(params.itemId) || (size !== null && size !== 'small')) {
          return createErrorResponse('invalid_request');
        }
        const gate = store.libraries.requireLibraryUse(guarded.caller.account, params.libraryId);
        if ('error' in gate) {
          return createErrorResponse('not_found');
        }
        const { library } = gate;
        const unreadable = guarded.caller.account.isAdmin
          ? library.availability === 'unavailable'
          : library.availability !== 'available';
        if (unreadable) {
          return createErrorResponse('library_unavailable', 'The library is not available right now.');
        }
        const cover = store.libraries.coverImage(library, params.itemId);
        if (cover === undefined) {
          return createErrorResponse('not_found');
        }
        // The mock does not scale: the small picture is the same bytes under its own ETag.
        return coverResponse(request, size === null ? cover : { ...cover, etag: cover.etag.replace(/"$/, '-small"') });
      },
    ),
  ];
}
