import { http, HttpResponse, type HttpHandler } from 'msw';
import { codePointLength, type EntitySymbol, type ErrorResponse, type Library, type LibraryFolder, type LibrarySort } from '../../api';
import { carriesCredentials, MISSING_ROOT_PREFIX, SERVER_STORAGE_ROOT, UNREADABLE_ROOT_PREFIX } from '../libraries';
import type { MockLibraryKind } from '../libraryFixtures';
import {
  abortedAfterDelay,
  createErrorResponse,
  emptyNoContent,
  type ContractFieldProblem,
  guard,
  isUuid,
  type LibraryParams,
  nameDescriptionProblems,
  nameShapeProblems,
  readJsonObject,
  type RouteContext,
  symbolProblems,
  symbolShapeRefusal,
  unknownFieldProblems,
  validationFailed,
} from './common';

const ITEM_ID_PATTERN = /^[A-Za-z0-9_-]{1,1280}$/;
const KINDS: readonly string[] = ['server_folder', 'nas_mount'];
const SORTS: readonly string[] = ['default', 'name', 'newest'];

interface Fields {
  name?: string;
  kind?: MockLibraryKind;
  rootPath?: string;
  expectedMountSource?: string | null;
  enabled?: boolean;
  symbol?: EntitySymbol | null;
}

/**
 * The member rules of LibraryCreate and LibraryUpdate (DR-AUDIO-002). The problem names are the
 * ones libraries Q3 recommends plus the server's own (A6): `required`, `inside_data_root`, `not_changeable`, `too_short`,
 * `too_long`, `invalid_type`, `invalid_format`, `invalid_value`, `unavailable`, `credentials_not_allowed` (the server's codes, I6.5).
 */
function fieldsOf(body: Record<string, unknown>, create: boolean): { problems: ContractFieldProblem[]; fields: Fields } {
  const allowed = create
    ? ['name', 'kind', 'rootPath', 'expectedMountSource', 'enabled', 'symbol']
    : ['name', 'rootPath', 'expectedMountSource', 'enabled', 'published', 'symbol'];
  const problems = unknownFieldProblems(body, allowed);
  const fields: Fields = {};

  if (create || 'name' in body) {
    const shape = nameShapeProblems(body, create);
    const checked = nameDescriptionProblems(body, { nameMax: 100 });
    problems.push(...shape, ...checked.problems);
    if (shape.length === 0 && checked.problems.length === 0 && checked.name !== undefined) {
      fields.name = checked.name;
    }
  }
  if (create) {
    if (typeof body.kind !== 'string' || !KINDS.includes(body.kind)) {
      problems.push({ field: '/kind', problem: body.kind === undefined ? 'required' : 'invalid_value' });
    } else {
      fields.kind = body.kind as MockLibraryKind;
    }
  }
  // A server folder may omit the root: the server then creates its own folder (ADR 0063). A share needs one.
  const rootRequired = create && body.kind === 'nas_mount';
  if (rootRequired || 'rootPath' in body) {
    if (typeof body.rootPath !== 'string') {
      problems.push({ field: '/rootPath', problem: body.rootPath === undefined || body.rootPath === null ? 'required' : 'invalid_type' });
    } else if (!body.rootPath.startsWith('/')) {
      problems.push({ field: '/rootPath', problem: 'invalid_format' });
    } else if (codePointLength(body.rootPath) > 1024) {
      problems.push({ field: '/rootPath', problem: 'too_long' });
    } else if (carriesCredentials(body.rootPath)) {
      problems.push({ field: '/rootPath', problem: 'credentials_not_allowed' });
    } else if (body.rootPath === SERVER_STORAGE_ROOT || body.rootPath.startsWith(`${SERVER_STORAGE_ROOT}/`)) {
      // A root inside the server's own library storage is refused (createLibrary, ADR 0063).
      problems.push({ field: '/rootPath', problem: 'inside_data_root' });
    } else if (body.rootPath.startsWith(UNREADABLE_ROOT_PREFIX)) {
      problems.push({ field: '/rootPath', problem: 'unavailable' });
    } else if (body.rootPath.startsWith(MISSING_ROOT_PREFIX)) {
      // The mock's stand-in for "the server cannot read this folder" (libraries E1).
      problems.push({ field: '/rootPath', problem: 'unavailable' });
    } else {
      fields.rootPath = body.rootPath;
    }
  }
  if ('expectedMountSource' in body) {
    const source = body.expectedMountSource;
    if (source !== null && typeof source !== 'string') {
      problems.push({ field: '/expectedMountSource', problem: 'invalid_type' });
    } else if (typeof source === 'string' && codePointLength(source) > 1024) {
      problems.push({ field: '/expectedMountSource', problem: 'too_long' });
    } else if (typeof source === 'string' && carriesCredentials(source)) {
      problems.push({ field: '/expectedMountSource', problem: 'credentials_not_allowed' });
    } else {
      fields.expectedMountSource = source;
    }
  }
  if ('enabled' in body) {
    if (typeof body.enabled !== 'boolean') {
      problems.push({ field: '/enabled', problem: 'invalid_type' });
    } else {
      fields.enabled = body.enabled;
    }
  }
  const chosen = symbolProblems(body);
  problems.push(...chosen.problems);
  fields.symbol = chosen.symbol;
  if (!create && 'published' in body && body.published !== false) {
    // `published` is the constant false: publishing goes through publishLibrary.
    problems.push({ field: '/published', problem: 'invalid_value' });
  }
  return { problems, fields };
}

/**
 * listLibraries, createLibrary, updateLibrary, deleteLibrary, publishLibrary and browseLibrary
 * (C6.1) against the library store (`store.libraries`). Check order as the other mock routes:
 * rights (`403`), path ID (`400 invalid_request`), body (schema), lookup (`404`), then the state
 * rules (`409`). The administrator-only writes answer a standard user `403 forbidden`.
 *
 * Contract gaps, answered as the design recommends: the contract has no paging for browseLibrary
 * (browse-library Q1), so the whole folder comes in one response; the in-use refusal also covers
 * unpublishing (D-229, App API 1.11.1) and carries no session list (libraries Q1); the problems of a
 * rejected root or mount are not catalogued (libraries Q3).
 */
export function createLibraryRoutes(ctx: RouteContext): HttpHandler[] {
  const { store, endpoint } = ctx;

  // Every blocking session, for the administrator (1.8.0, D-207); none for a library the control marked used.
  const inUse = (library: { readonly id: string; readonly name: string }) =>
    createErrorResponse('library_in_use', `${library.name} is used by playback, so it cannot be changed or deleted now.`, {
      sessionIds: store.libraries.blockingSessionIds(library.id),
    });

  return [
    http.get<never, never, { items: Library[] } | ErrorResponse>(endpoint('/libraries'), async ({ request }) => {
      const guarded = guard(ctx, request);
      if ('response' in guarded) {
        return guarded.response;
      }
      const { account } = guarded.caller;
      if (!store.libraries.canBrowse(account)) {
        return createErrorResponse('forbidden');
      }
      if (await abortedAfterDelay(store, request)) {
        return HttpResponse.error();
      }
      return HttpResponse.json({ items: store.libraries.visibleTo(account) }, { status: 200 });
    }),

    http.post<never, never, Library | ErrorResponse>(endpoint('/libraries'), async ({ request }) => {
      const guarded = guard(ctx, request, { admin: true });
      if ('response' in guarded) {
        return guarded.response;
      }
      const parsed = await readJsonObject(request);
      if ('response' in parsed) {
        return parsed.response;
      }
      const refusal = symbolShapeRefusal(parsed.body);
      if (refusal) {
        return refusal;
      }
      const { problems, fields } = fieldsOf(parsed.body, true);
      // A share names the mount source the server expects (FR-AUDIO-015).
      if (
        fields.kind === 'nas_mount' &&
        !problems.some((p) => p.field === '/expectedMountSource') &&
        (fields.expectedMountSource ?? '').trim() === ''
      ) {
        problems.push({ field: '/expectedMountSource', problem: 'required' });
      }
      if (problems.length > 0) {
        return validationFailed(problems);
      }
      if (await abortedAfterDelay(store, request)) {
        return HttpResponse.error();
      }
      if (store.libraries.nameTaken(fields.name!)) {
        return createErrorResponse('name_taken', `A library called "${fields.name!}" already exists.`);
      }
      const library = store.libraries.create({
        name: fields.name!,
        kind: fields.kind!,
        rootPath: fields.rootPath,
        expectedMountSource: fields.expectedMountSource ?? null,
        enabled: fields.enabled ?? true,
        symbol: fields.symbol,
      });
      const location = `${new URL(request.url).pathname}/${library.id}`;
      return HttpResponse.json(store.libraries.viewFor(guarded.caller.account, library), {
        status: 201,
        headers: { Location: location },
      });
    }),

    http.patch<LibraryParams, never, Library | ErrorResponse>(
      endpoint('/libraries/:libraryId'),
      async ({ request, params }) => {
        const guarded = guard(ctx, request, { admin: true });
        if ('response' in guarded) {
          return guarded.response;
        }
        if (!isUuid(params.libraryId)) {
          return createErrorResponse('invalid_request');
        }
        const parsed = await readJsonObject(request);
        if ('response' in parsed) {
          return parsed.response;
        }
        const { body } = parsed;
        const refusal = symbolShapeRefusal(body);
        if (refusal) {
          return refusal;
        }
        const { problems, fields } = fieldsOf(body, false);
        if (problems.length === 0 && Object.keys(body).length === 0) {
          problems.push({ field: '', problem: 'empty' });
        }
        // The body is validated before the lookup (as publishLibrary does); the share rule needs the library.
        const library = store.libraries.find(params.libraryId);
        if (library !== undefined) {
          const nextSource = 'expectedMountSource' in fields ? fields.expectedMountSource : library.expectedMountSource;
          if (
            library.kind === 'nas_mount' &&
            !problems.some((p) => p.field === '/expectedMountSource') &&
            (nextSource ?? '').trim() === ''
          ) {
            problems.push({ field: '/expectedMountSource', problem: 'required' });
          }
          // A server-created library keeps the folder the server made for it.
          // The same root sent again is a no-op; any other root is `not_changeable`.
          if (library.serverCreated && typeof body.rootPath === 'string') {
            const own = problems.findIndex((p) => p.field === '/rootPath' && p.problem === 'inside_data_root');
            if (body.rootPath === library.rootPath) {
              if (own >= 0) {
                problems.splice(own, 1);
              }
              delete fields.rootPath;
            } else if (own >= 0 || !problems.some((p) => p.field === '/rootPath')) {
              if (own >= 0) {
                problems.splice(own, 1);
              }
              problems.push({ field: '/rootPath', problem: 'not_changeable' });
            }
          }
        }
        if (problems.length > 0) {
          return validationFailed(problems);
        }
        if (await abortedAfterDelay(store, request)) {
          return HttpResponse.error();
        }
        if (library === undefined) {
          return createErrorResponse('not_found', 'The library does not exist.');
        }
        if (fields.name !== undefined && store.libraries.nameTaken(fields.name, library.id)) {
          return createErrorResponse('name_taken', `A library called "${fields.name}" already exists.`);
        }
        // A rename never conflicts with a queue (libraries E5); a change of path, mount, enabling or publication does.
        const touchesUse =
          (fields.rootPath !== undefined && fields.rootPath !== library.rootPath) ||
          ('expectedMountSource' in fields && fields.expectedMountSource !== library.expectedMountSource) ||
          (fields.enabled !== undefined && fields.enabled !== library.enabled) ||
          (body.published === false && library.published);
        if (touchesUse && store.libraries.isInUse(library.id)) {
          return inUse(library);
        }
        store.libraries.update(library, {
          name: fields.name,
          rootPath: fields.rootPath,
          expectedMountSource: 'expectedMountSource' in fields ? fields.expectedMountSource : undefined,
          enabled: fields.enabled,
          published: body.published === false ? false : undefined,
          symbol: fields.symbol,
        });
        return HttpResponse.json(store.libraries.viewFor(guarded.caller.account, library), { status: 200 });
      },
    ),

    http.delete<LibraryParams, never, null | ErrorResponse>(
      endpoint('/libraries/:libraryId'),
      async ({ request, params }) => {
        const guarded = guard(ctx, request, { admin: true });
        if ('response' in guarded) {
          return guarded.response;
        }
        if (!isUuid(params.libraryId)) {
          return createErrorResponse('invalid_request');
        }
        const deleteFilesParam = new URL(request.url).searchParams.get('deleteFiles');
        if (deleteFilesParam !== null && deleteFilesParam !== 'true' && deleteFilesParam !== 'false') {
          return createErrorResponse('invalid_request');
        }
        if (await abortedAfterDelay(store, request)) {
          return HttpResponse.error();
        }
        const library = store.libraries.find(params.libraryId);
        if (library === undefined) {
          return createErrorResponse('not_found', 'The library does not exist.');
        }
        // A server-created library takes its files with it: the caller must confirm (FR-AUDIO-019).
        if (library.serverCreated && deleteFilesParam !== 'true') {
          return validationFailed([{ field: 'deleteFiles', problem: 'required' }]);
        }
        if (store.libraries.isInUse(library.id)) {
          return inUse(library);
        }
        store.libraries.remove(library);
        return emptyNoContent();
      },
    ),

    http.post<LibraryParams, never, Library | ErrorResponse>(
      endpoint('/libraries/:libraryId/publish'),
      async ({ request, params }) => {
        const guarded = guard(ctx, request, { admin: true });
        if ('response' in guarded) {
          return guarded.response;
        }
        if (!isUuid(params.libraryId)) {
          return createErrorResponse('invalid_request');
        }
        const parsed = await readJsonObject(request);
        if ('response' in parsed) {
          return parsed.response;
        }
        const { body } = parsed;
        const problems = unknownFieldProblems(body, ['audienceAcknowledged']);
        if (body.audienceAcknowledged === undefined) {
          problems.push({ field: '/audienceAcknowledged', problem: 'required' });
        } else if (body.audienceAcknowledged !== true) {
          problems.push({ field: '/audienceAcknowledged', problem: 'invalid_value' });
        }
        if (problems.length > 0) {
          return validationFailed(problems);
        }
        if (await abortedAfterDelay(store, request)) {
          return HttpResponse.error();
        }
        const library = store.libraries.find(params.libraryId);
        if (library === undefined) {
          return createErrorResponse('not_found', 'The library does not exist.');
        }
        // Publishing a disabled or unavailable library is allowed; readers see it once it is usable (libraries Q8).
        store.libraries.publish(library);
        return HttpResponse.json(store.libraries.viewFor(guarded.caller.account, library), { status: 200 });
      },
    ),

    http.get<LibraryParams, never, LibraryFolder | ErrorResponse>(
      endpoint('/libraries/:libraryId/items'),
      async ({ request, params }) => {
        const guarded = guard(ctx, request);
        if ('response' in guarded) {
          return guarded.response;
        }
        const { account } = guarded.caller;
        if (!isUuid(params.libraryId)) {
          return createErrorResponse('invalid_request');
        }
        const folderParam = new URL(request.url).searchParams.get('folderId');
        if (folderParam !== null && !ITEM_ID_PATTERN.test(folderParam)) {
          return createErrorResponse('invalid_request');
        }
        const sortParam = new URL(request.url).searchParams.get('sort');
        if (sortParam !== null && !SORTS.includes(sortParam)) {
          return createErrorResponse('invalid_request');
        }
        // `use:library`: a caller without effective Use (no publication path, no grant) reads the
        // library as missing, as does an unknown ID (FR-PERM-004, FR-AUDIO-013). Administrators and
        // grant holders may browse unpublished and disabled libraries (browse-library Q3).
        const gate = store.libraries.requireLibraryUse(account, params.libraryId);
        if ('error' in gate) {
          return createErrorResponse('not_found', 'The library does not exist.');
        }
        const { library } = gate;
        const unreadable = account.isAdmin
          ? library.availability === 'unavailable'
          : library.availability !== 'available';
        if (unreadable) {
          // Nothing from a fallback folder is ever shown (FR-AUDIO-015 "Missing mount").
          return createErrorResponse('library_unavailable', 'The library is not available right now.');
        }
        if (await abortedAfterDelay(store, request)) {
          return HttpResponse.error();
        }
        // The contract does not say whether the library or the folder is missing (browse-library Q2).
        const view = store.libraries.folderView(library, folderParam, (sortParam ?? 'default') as LibrarySort);
        if (view === undefined) {
          return createErrorResponse('not_found', 'The folder does not exist.');
        }
        return HttpResponse.json(view, { status: 200 });
      },
    ),
  ];
}
