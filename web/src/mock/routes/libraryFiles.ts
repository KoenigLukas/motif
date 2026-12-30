import { http, HttpResponse, type HttpHandler } from 'msw';
import type { ErrorResponse, LibraryEntry, LibraryFolder } from '../../api';
import type { MockLibrary } from '../libraries';
import { entryNameFieldProblem, folderImageRank, sniffContent } from '../libraryFiles';
import {
  type Caller,
  createErrorResponse,
  delayWithSignal,
  emptyNoContent,
  type ContractFieldProblem,
  guard,
  isUuid,
  type LibraryParams,
  readJsonObject,
  type RouteContext,
  unknownFieldProblems,
  validationFailed,
} from './common';

interface ItemParams extends LibraryParams {
  itemId: string;
}

const ITEM_ID_PATTERN = /^[A-Za-z0-9_-]{1,1280}$/;

/** The answer of the gates every write shares: the library and the caller, or the refusal. */
type Gated =
  | { readonly library: MockLibrary; readonly caller: Caller }
  | { readonly response: HttpResponse<ErrorResponse> };

/**
 * uploadLibraryFile, createLibraryFolder, deleteLibraryItem and setLibraryFolderOrder (FEAT-021.11,
 * D-176, ADR 0063, ADR 0064) against the library store, in the refusal order of the server
 * (`libraries_upload.go`): credential; malformed path ID, `itemId` or `folderId` (`400
 * invalid_request`, before the rights gate, "Request rules"); the `manage:library` gate (`404`
 * without Use, `403` with Use only, FR-PERM-006); library `404`; a NAS (`409 library_read_only`);
 * `409 library_unavailable`; a server folder that is not writable (`409 library_read_only`); then
 * the request: the name (`400 validation_failed`), the folder or item (`404`), for an upload the
 * Content-Type (`400 invalid_content_type`), the size (`413`, decided before a concurrency slot is
 * taken) and the slot (`429`), then the rules of the write. Setting the order is saved server data
 * and works on every kind of library: only `library_unavailable` applies to it.
 *
 * Deliberate mock deviation: a missing `Content-Length` is accepted (a service worker cannot see
 * it), the length of the body then decides the size; the server answers `400 invalid_request`.
 * A name is compared with the entries of the folder ignoring case; a folder that holds only its
 * folder image is not empty.
 */
export function createLibraryFileRoutes(ctx: RouteContext): HttpHandler[] {
  const { store, endpoint } = ctx;

  /** Credential, malformed IDs (`ids`: the ones that must match the item pattern), rights, then the library's state. */
  function gate(
    request: Request,
    params: LibraryParams,
    options: { readonly write: boolean; readonly ids?: readonly (string | null)[] },
  ): Gated {
    const guarded = guard(ctx, request);
    if ('response' in guarded) {
      return { response: guarded.response };
    }
    if (!isUuid(params.libraryId) || (options.ids ?? []).some((id) => id !== null && !ITEM_ID_PATTERN.test(id))) {
      return { response: createErrorResponse('invalid_request') };
    }
    const result = store.libraries.requireLibraryManage(guarded.caller.account, params.libraryId);
    if ('error' in result) {
      return {
        response:
          result.error === 'forbidden'
            ? createErrorResponse('forbidden', 'You cannot change this library.')
            : createErrorResponse('not_found', 'The library does not exist.'),
      };
    }
    const { library } = result;
    const refusal = stateRefusal(library, options.write);
    return refusal === null ? { library, caller: guarded.caller } : { response: refusal };
  }

  /**
   * A NAS is read-only, then `409 library_unavailable`, and for a write a server folder that is not
   * writable is read-only too.
   */
  function stateRefusal(library: MockLibrary, write: boolean): HttpResponse<ErrorResponse> | null {
    const readOnly = () => createErrorResponse('library_read_only', 'motif cannot add or remove files in this library.');
    if (write && library.kind !== 'server_folder') {
      return readOnly();
    }
    if (library.availability === 'unavailable') {
      return createErrorResponse('library_unavailable', 'The library is not available right now.');
    }
    return write && !library.writable ? readOnly() : null;
  }

  async function delayed(request: Request, ms: number): Promise<boolean> {
    const total = ms + store.getState().delayMs;
    if (total > 0) {
      await delayWithSignal(total, request.signal);
    }
    return request.signal.aborted;
  }

  const nameTaken = (name: string) => createErrorResponse('name_taken', `"${name}" already exists here.`);
  const folderMissing = () => createErrorResponse('not_found', 'The folder does not exist.');

  return [
    http.post<LibraryParams, never, { itemId: string; name: string; role: 'audio' | 'cover' } | ErrorResponse>(
      endpoint('/libraries/:libraryId/files'),
      async ({ request, params }) => {
        const url = new URL(request.url);
        const folderParam = url.searchParams.get('folderId');
        const name = url.searchParams.get('name');
        const gated = gate(request, params, { write: true, ids: [folderParam] });
        if ('response' in gated) {
          return gated.response;
        }
        const { library } = gated;
        const nameProblem = name === null ? 'required' : entryNameFieldProblem(name);
        if (nameProblem !== null || name === null) {
          return validationFailed([{ field: 'name', problem: nameProblem ?? 'required' }]);
        }
        const { files } = store.libraries;
        if (!files.folderExists(library, folderParam)) {
          return folderMissing();
        }
        if (files.pathTooLong(library, folderParam, name)) {
          return validationFailed([{ field: 'name', problem: 'invalid_format' }]);
        }
        const mediaType = (request.headers.get('Content-Type') ?? '').split(';', 1)[0]?.trim().toLowerCase();
        if (mediaType !== 'application/octet-stream') {
          return createErrorResponse('invalid_content_type', 'Content-Type must be application/octet-stream.');
        }
        const tooLarge = () => createErrorResponse('body_too_large', 'The file is over the largest upload size.');
        // The size is decided before a slot is taken: from Content-Length when it is there, else from the body.
        const declared = request.headers.get('Content-Length');
        if (declared !== null && Number(declared) > files.maxBytes) {
          return tooLarge();
        }
        const bytes = new Uint8Array(await request.arrayBuffer());
        if (bytes.length > files.maxBytes) {
          return tooLarge();
        }
        const release = files.begin();
        if (release === null) {
          return createErrorResponse('rate_limited', 'Too many uploads are running. Try again shortly.', undefined, {
            'Retry-After': '1',
          });
        }
        try {
          const content = sniffContent(bytes);
          if (content === null) {
            return createErrorResponse('item_unsupported', `${name} is not a supported audio or image file.`);
          }
          // An image is accepted only as the folder image (cover, folder or front).
          if (content.kind === 'image' && folderImageRank(name) < 0) {
            return createErrorResponse('item_unsupported', 'An image must be named cover, folder or front.');
          }
          if (files.nameTaken(library, folderParam, name)) {
            return nameTaken(name);
          }
          if (await delayed(request, files.delayMs)) {
            return HttpResponse.error();
          }
          if (files.failsWithStorageFull()) {
            return createErrorResponse('storage_full', 'The server has no space left for this file.');
          }
          // Another upload may have taken the name, or the folder may be gone, meanwhile.
          if (!files.folderExists(library, folderParam)) {
            return folderMissing();
          }
          if (files.nameTaken(library, folderParam, name)) {
            return nameTaken(name);
          }
          const node = files.storeFile(library, folderParam, name, content, bytes);
          return HttpResponse.json({ itemId: node.id, name: node.name, role: content.kind === 'image' ? 'cover' : 'audio' }, { status: 201 });
        } finally {
          release();
        }
      },
    ),

    http.post<LibraryParams, never, LibraryEntry | ErrorResponse>(
      endpoint('/libraries/:libraryId/folders'),
      async ({ request, params }) => {
        const gated = gate(request, params, { write: true });
        if ('response' in gated) {
          return gated.response;
        }
        const { library } = gated;
        const parsed = await readJsonObject(request);
        if ('response' in parsed) {
          return parsed.response;
        }
        const { body } = parsed;
        const problems: ContractFieldProblem[] = unknownFieldProblems(body, ['parentFolderId', 'name']);
        const parent = body.parentFolderId;
        if (parent === undefined) {
          problems.push({ field: '/parentFolderId', problem: 'required' });
        } else if (parent !== null && (typeof parent !== 'string' || !ITEM_ID_PATTERN.test(parent))) {
          problems.push({ field: '/parentFolderId', problem: 'invalid_value' });
        }
        if (typeof body.name !== 'string') {
          problems.push({ field: '/name', problem: body.name === undefined ? 'required' : 'invalid_type' });
        } else {
          const problem = entryNameFieldProblem(body.name);
          if (problem !== null) {
            problems.push({ field: '/name', problem });
          }
        }
        if (problems.length > 0) {
          return validationFailed(problems);
        }
        const parentId = parent as string | null;
        const name = body.name as string;
        if (!store.libraries.files.folderExists(library, parentId)) {
          return folderMissing();
        }
        if (store.libraries.files.pathTooLong(library, parentId, name)) {
          return validationFailed([{ field: '/name', problem: 'invalid_format' }]);
        }
        if (store.libraries.files.nameTaken(library, parentId, name)) {
          return nameTaken(name);
        }
        return HttpResponse.json(store.libraries.files.createFolder(library, parentId, name), { status: 201 });
      },
    ),

    http.delete<ItemParams, never, null | ErrorResponse>(
      endpoint('/libraries/:libraryId/items/:itemId'),
      async ({ request, params }) => {
        const gated = gate(request, params, { write: true, ids: [params.itemId] });
        if ('response' in gated) {
          return gated.response;
        }
        const { library, caller } = gated;
        const node = library.nodes.get(params.itemId);
        if (node === undefined) {
          return createErrorResponse('not_found', 'The file or folder does not exist.');
        }
        const { files } = store.libraries;
        if (node.type === 'file') {
          // Every queue row counts, a played one too. `details.sessionId` only for a caller with Use on the origin.
          const session = store.libraries.queuedIn(library.id, node.id);
          if (session !== undefined || store.libraries.isItemQueued(library.id, node.id)) {
            return createErrorResponse(
              'library_in_use',
              `${node.name} is in a playback queue, so it cannot be deleted now.`,
              session !== undefined && store.canUseTarget(caller.account, session.origin)
                ? { sessionId: session.id }
                : undefined,
            );
          }
        } else if (files.hasChildren(library, node.id)) {
          return validationFailed([{ field: 'itemId', problem: 'not_empty' }]);
        }
        if (await delayed(request, 0)) {
          return HttpResponse.error();
        }
        files.deleteItem(library, node);
        return emptyNoContent();
      },
    ),

    http.put<LibraryParams, never, LibraryFolder | ErrorResponse>(
      endpoint('/libraries/:libraryId/order'),
      async ({ request, params }) => {
        const gated = gate(request, params, { write: false });
        if ('response' in gated) {
          return gated.response;
        }
        const { library } = gated;
        const parsed = await readJsonObject(request);
        if ('response' in parsed) {
          return parsed.response;
        }
        const { body } = parsed;
        const problems: ContractFieldProblem[] = unknownFieldProblems(body, ['folderId', 'itemIds']);
        const folder = body.folderId;
        if (folder === undefined) {
          problems.push({ field: '/folderId', problem: 'required' });
        } else if (folder !== null && (typeof folder !== 'string' || !ITEM_ID_PATTERN.test(folder))) {
          problems.push({ field: '/folderId', problem: 'invalid_value' });
        }
        const ids = body.itemIds;
        if (!Array.isArray(ids)) {
          problems.push({ field: '/itemIds', problem: ids === undefined ? 'required' : 'invalid_type' });
        } else if (ids.length > 5000) {
          problems.push({ field: '/itemIds', problem: 'too_many' });
        } else if (!ids.every((id) => typeof id === 'string' && ITEM_ID_PATTERN.test(id))) {
          problems.push({ field: '/itemIds', problem: 'invalid_value' });
        }
        if (problems.length > 0) {
          return validationFailed(problems);
        }
        const folderId = folder as string | null;
        const itemIds = ids as string[];
        const { files } = store.libraries;
        if (!files.folderExists(library, folderId)) {
          return folderMissing();
        }
        // Each ID must be an entry of the folder and may be named once (E13: the folder changed meanwhile).
        const entries = files.orderableIds(library, folderId);
        const seen = new Set<string>();
        const listProblems: ContractFieldProblem[] = [];
        for (const id of itemIds) {
          if (seen.has(id)) {
            listProblems.push({ field: '/itemIds', problem: 'duplicate' });
          } else if (!entries.has(id)) {
            listProblems.push({ field: '/itemIds', problem: 'not_in_folder' });
          }
          seen.add(id);
        }
        if (listProblems.length > 0) {
          return validationFailed(listProblems);
        }
        if (await delayed(request, 0)) {
          return HttpResponse.error();
        }
        files.setOrder(library, folderId, itemIds);
        const view = store.libraries.folderView(library, folderId, 'default');
        if (view === undefined) {
          return folderMissing();
        }
        return HttpResponse.json(view, { status: 200 });
      },
    ),
  ];
}
