import { http, HttpResponse, type HttpHandler } from 'msw';
import type { ErrorResponse, PlaybackSummary, RemovalResult, SpeakerGroup } from '../../api';
import { newId } from '../ids';
import type { MockSpeakerGroup } from '../permissions';
import {
  byName,
  type Caller,
  createErrorResponse,
  type ContractFieldProblem,
  guard,
  isUuid,
  nameDescriptionProblems,
  nameDescriptionShapeProblems,
  readJsonObject,
  symbolProblems,
  symbolShapeRefusal,
  type RouteContext,
  unknownFieldProblems,
  validationFailed,
} from './common';

interface SpeakerGroupParams {
  speakerGroupId: string;
}

type FoundSpeakerGroup =
  | { readonly group: MockSpeakerGroup; readonly manage: boolean }
  | { readonly response: HttpResponse<ErrorResponse> };

type ListKey = 'speakerIds' | 'addSpeakerIds' | 'removeSpeakerIds';

/**
 * listSpeakerGroups, createSpeakerGroup, getSpeakerGroup, updateSpeakerGroup, deleteSpeakerGroup:
 * the speaker-group operations of A4 (server/docs/internals.md, "Speaker groups"), against the
 * mock store.
 */
export function createSpeakerGroupRoutes(ctx: RouteContext): HttpHandler[] {
  const { store, endpoint } = ctx;

  function playbackOf(caller: Caller, group: MockSpeakerGroup): PlaybackSummary {
    return store.playback.itemSummary(caller.account, { kind: 'speakerGroup', id: group.id });
  }

  function viewOf(caller: Caller, group: MockSpeakerGroup): SpeakerGroup {
    const members = group.memberIds
      .map((id) => store.findSpeaker(id)!)
      .sort(byName)
      .map((speaker) => ({ id: speaker.id, name: speaker.name, online: speaker.online }));
    return {
      id: group.id,
      name: group.name,
      description: group.description,
      symbol: group.symbol ?? null,
      members,
      playback: playbackOf(caller, group),
      rights: store.rightsOnSpeakerGroup(caller.account, group.id),
    };
  }

  /** Path ID, then no group or no Use `404` (FR-PERM-004, a hidden group reads as a missing one). */
  function find(caller: Caller, groupId: string): FoundSpeakerGroup {
    if (!isUuid(groupId)) {
      return { response: createErrorResponse('invalid_request') };
    }
    const group = store.permissions.findSpeakerGroup(groupId);
    const rights = group ? store.rightsOnSpeakerGroup(caller.account, groupId) : null;
    if (!group || !rights?.use) {
      return { response: createErrorResponse('not_found') };
    }
    return { group, manage: rights.manage };
  }

  function findManaged(caller: Caller, groupId: string): FoundSpeakerGroup {
    const found = find(caller, groupId);
    if ('response' in found) {
      return found;
    }
    return found.manage
      ? found
      : { response: createErrorResponse('forbidden', 'You need Manage on this speaker group.') };
  }

  function nameTaken(name: string, exceptId?: string): boolean {
    return store.speakerGroups.some(
      (other) => other.id !== exceptId && other.name.toLowerCase() === name.toLowerCase(),
    );
  }

  /** Name and description rules shared by create and update (DR-GRP-001). */
  function fieldProblems(body: Record<string, unknown>): {
    problems: ContractFieldProblem[];
    name?: string;
    description?: string | null;
  } {
    return nameDescriptionProblems(body, { nameMax: 100, descriptionMax: 1000 });
  }

  /** Reads one speaker ID list: type, ID format and repeats are schema-level problems. */
  function readList(
    body: Record<string, unknown>,
    key: ListKey,
    problems: ContractFieldProblem[],
  ): string[] {
    const ids: string[] = [];
    if (!(key in body)) {
      return ids;
    }
    const value = body[key];
    if (!Array.isArray(value)) {
      problems.push({ field: `/${key}`, problem: value === null ? 'required' : 'invalid_type' });
      return ids;
    }
    value.forEach((item, index) => {
      if (typeof item !== 'string') {
        problems.push({ field: `/${key}/${index}`, problem: 'invalid_type' });
      } else if (!isUuid(item)) {
        problems.push({ field: `/${key}/${index}`, problem: 'invalid_format' });
      } else if (value.indexOf(item) !== index) {
        problems.push({ field: `/${key}/${index}`, problem: 'duplicate' });
      } else {
        ids.push(item);
      }
    });
    return ids;
  }

  /**
   * A listed speaker that is unknown or hidden is `400 unknown_speaker` (both answer alike,
   * FR-PERM-004); one with Use but no Manage is `403`. Returns the refusal, if any.
   */
  function speakerRefusal(
    caller: Caller,
    lists: readonly { key: ListKey; ids: readonly string[] }[],
    forbiddenMessage: string,
  ): HttpResponse<ErrorResponse> | null {
    const unknown: ContractFieldProblem[] = [];
    for (const { key, ids } of lists) {
      ids.forEach((id, index) => {
        if (!store.rightsOnSpeaker(caller.account, id).use) {
          unknown.push({ field: `/${key}/${index}`, problem: 'unknown_speaker' });
        }
      });
    }
    if (unknown.length > 0) {
      return createErrorResponse('validation_failed', 'Validation failed.', {
        fields: unknown,
      });
    }
    const listed = lists.flatMap(({ ids }) => ids);
    if (listed.some((id) => !store.rightsOnSpeaker(caller.account, id).manage)) {
      return createErrorResponse('forbidden', forbiddenMessage);
    }
    return null;
  }

  function groupChanged(id: string) {
    return { type: 'resource_changed', resourceType: 'speakerGroup', resourceId: id } as const;
  }

  function speakerChanged(id: string) {
    return { type: 'resource_changed', resourceType: 'speaker', resourceId: id } as const;
  }

  return [
    http.get<never, never, { items: SpeakerGroup[] } | ErrorResponse>(
      endpoint('/speaker-groups'),
      ({ request }) => {
        const guarded = guard(ctx, request);
        if ('response' in guarded) {
          return guarded.response;
        }
        const { caller } = guarded;
        const items = store.speakerGroups
          .filter((group) => store.rightsOnSpeakerGroup(caller.account, group.id).use)
          .sort(byName)
          .map((group) => viewOf(caller, group));
        return HttpResponse.json({ items }, { status: 200 });
      },
    ),

    http.post<never, never, SpeakerGroup | ErrorResponse>(
      endpoint('/speaker-groups'),
      async ({ request }) => {
        const guarded = guard(ctx, request);
        if ('response' in guarded) {
          return guarded.response;
        }
        const { caller } = guarded;
        const parsed = await readJsonObject(request);
        if ('response' in parsed) {
          return parsed.response;
        }
        const { body } = parsed;
        const badSymbol = symbolShapeRefusal(body);
        if (badSymbol) {
          return badSymbol;
        }
        const shape = [
          ...unknownFieldProblems(body, ['name', 'description', 'symbol', 'speakerIds']),
          ...nameDescriptionShapeProblems(body),
        ];
        if (!('name' in body)) {
          shape.push({ field: '/name', problem: 'required' });
        }
        const speakerIds = readList(body, 'speakerIds', shape);
        const { problems, name, description } = fieldProblems(body);
        const chosen = symbolProblems(body);
        const all = [...shape, ...problems, ...chosen.problems];
        if (all.length > 0) {
          return validationFailed(all);
        }
        // Only an administrator creates an empty group (FR-GRP-001).
        if (speakerIds.length === 0 && !caller.account.isAdmin) {
          return createErrorResponse('forbidden', 'Choose at least one speaker you manage.');
        }
        const refusal = speakerRefusal(
          caller,
          [{ key: 'speakerIds', ids: speakerIds }],
          'You need Manage on every initial member.',
        );
        if (refusal) {
          return refusal;
        }
        if (nameTaken(name!)) {
          return createErrorResponse(
            'name_taken',
            `A speaker group called "${name!}" already exists.`,
          );
        }
        const group: MockSpeakerGroup = {
          id: newId(store.getWorld().now()),
          name: name!,
          description: description ?? null,
          symbol: chosen.symbol ?? null,
          memberIds: [...speakerIds],
        };
        store.mutateAndEmit(
          () => {
            store.speakerGroups.push(group);
            if (!caller.account.isAdmin) {
              // The creator gets Use and Manage in the same step (FR-GRP-001).
              const own = store.permissions.directGrantsOf(caller.account.id).speakerGroups;
              store.permissions.replaceDirectGrants(caller.account.id, 'speakerGroups', [
                ...own,
                { itemId: group.id, manage: true },
              ]);
            }
          },
          [],
        );
        // The audience is read after the grants, so the creator is in it.
        store
          .getEventHub()
          .emit(groupChanged(group.id), { audience: store.speakerGroupAudience(group.id) });
        const location = `${new URL(request.url).pathname}/${group.id}`;
        return HttpResponse.json(viewOf(caller, group), {
          status: 201,
          headers: { Location: location },
        });
      },
    ),

    http.get<SpeakerGroupParams, never, SpeakerGroup | ErrorResponse>(
      endpoint('/speaker-groups/:speakerGroupId'),
      ({ request, params }) => {
        const guarded = guard(ctx, request);
        if ('response' in guarded) {
          return guarded.response;
        }
        const found = find(guarded.caller, params.speakerGroupId);
        if ('response' in found) {
          return found.response;
        }
        return HttpResponse.json(viewOf(guarded.caller, found.group), { status: 200 });
      },
    ),

    http.patch<SpeakerGroupParams, never, SpeakerGroup | ErrorResponse>(
      endpoint('/speaker-groups/:speakerGroupId'),
      async ({ request, params }) => {
        const guarded = guard(ctx, request);
        if ('response' in guarded) {
          return guarded.response;
        }
        const { caller } = guarded;
        if (!isUuid(params.speakerGroupId)) {
          return createErrorResponse('invalid_request');
        }
        const parsed = await readJsonObject(request);
        if ('response' in parsed) {
          return parsed.response;
        }
        const { body } = parsed;
        const badSymbol = symbolShapeRefusal(body);
        if (badSymbol) {
          return badSymbol;
        }
        // No Use is 404 first, then Use without Manage is 403, then the body rules.
        const found = findManaged(caller, params.speakerGroupId);
        if ('response' in found) {
          return found.response;
        }
        const { group } = found;
        const shape = [
          ...unknownFieldProblems(body, ['name', 'description', 'symbol', 'addSpeakerIds', 'removeSpeakerIds']),
          ...nameDescriptionShapeProblems(body),
        ];
        if (shape.length === 0 && Object.keys(body).length === 0) {
          shape.push({ field: '', problem: 'empty' });
        }
        const addSpeakerIds = readList(body, 'addSpeakerIds', shape);
        const removeSpeakerIds = readList(body, 'removeSpeakerIds', shape);
        if (shape.length === 0) {
          removeSpeakerIds.forEach((id, index) => {
            if (addSpeakerIds.includes(id)) {
              shape.push({ field: `/removeSpeakerIds/${index}`, problem: 'in_both_lists' });
            }
          });
        }
        if (shape.length > 0) {
          return validationFailed(shape);
        }
        const { problems, name, description } = fieldProblems(body);
        const chosen = symbolProblems(body);
        if (problems.length + chosen.problems.length > 0) {
          return validationFailed([...problems, ...chosen.problems]);
        }

        const membershipChange = addSpeakerIds.length > 0 || removeSpeakerIds.length > 0;
        const additions = addSpeakerIds.filter((id) => !group.memberIds.includes(id));
        const removals = removeSpeakerIds.filter((id) => group.memberIds.includes(id));
        if (membershipChange) {
          const refusal = speakerRefusal(
            caller,
            [
              { key: 'addSpeakerIds', ids: addSpeakerIds },
              { key: 'removeSpeakerIds', ids: removeSpeakerIds },
            ],
            'You need Manage on every speaker you add or remove.',
          );
          if (refusal) {
            return refusal;
          }
          // A session targeting the group blocks the change, whatever its lifecycle (FR-GRP-004).
          const session = store.speakerGroupSession(group.id);
          if (session !== undefined) {
            return createErrorResponse('target_playing', 'The group is playing.', {
              sessionId: session.id,
            });
          }
        }
        if (name !== undefined && nameTaken(name, group.id)) {
          return createErrorResponse(
            'name_taken',
            `A speaker group called "${name}" already exists.`,
          );
        }

        const changed = [...additions, ...removals];
        const before = new Map(changed.map((id) => [id, store.speakerAudience(id)]));
        store.mutateAndEmit(
          () => {
            if (name !== undefined) {
              group.name = name;
            }
            if (description !== undefined) {
              group.description = description;
            }
            // Omitted keeps the stored symbol; null clears it (D-236).
            if (chosen.symbol !== undefined) {
              group.symbol = chosen.symbol;
            }
            group.memberIds = [...group.memberIds.filter((id) => !removals.includes(id)), ...additions];
          },
          groupChanged(group.id),
          { audience: store.speakerGroupAudience(group.id) },
        );
        // Holders of the group gain or lose Use on the changed members: audiences before and after.
        for (const id of changed) {
          store.getEventHub().emit(speakerChanged(id), {
            audience: store.mergeAudiences(before.get(id)!, store.speakerAudience(id)),
          });
        }
        return HttpResponse.json(viewOf(caller, group), { status: 200 });
      },
    ),

    http.delete<SpeakerGroupParams, never, RemovalResult | ErrorResponse>(
      endpoint('/speaker-groups/:speakerGroupId'),
      ({ request, params }) => {
        const guarded = guard(ctx, request);
        if ('response' in guarded) {
          return guarded.response;
        }
        const found = findManaged(guarded.caller, params.speakerGroupId);
        if ('response' in found) {
          return found.response;
        }
        const { group } = found;
        const session = store.speakerGroupSession(group.id);
        if (session !== undefined && store.playback.removalStopFails(session)) {
          // The stop fails, so the transaction does not start: the group and its session stay (NFR-GRP-001).
          return createErrorResponse('node_refused', 'The playback could not be stopped.', {
            sessionId: session.id,
            speakerIds: store.playback
              .stopResultOf(session)
              .members.filter((member) => member.result === 'refused')
              .map((member) => member.speakerId),
          });
        }
        const groupAudience = store.speakerGroupAudience(group.id);
        const memberIds = [...group.memberIds];
        // Holders of the group lose the Use it gave on its members: the audiences before the delete.
        const memberAudiences = memberIds.map((id) => store.speakerAudience(id));
        // An offline member cannot confirm its cleanup (D-048).
        const stoppedSession: RemovalResult['stoppedSession'] =
          session === undefined ? null : store.playback.stopResultOf(session);
        // The session ends first, then the group goes with its memberships and grants.
        store.mutateAndEmit(
          () => {
            if (session !== undefined) {
              store.endPlaybackSession(session.id);
            }
            store.deleteSpeakerGroupRecord(group.id);
          },
          [],
        );
        const hub = store.getEventHub();
        if (session !== undefined) {
          hub.emit(
            { type: 'resource_deleted', resourceType: 'playbackSession', resourceId: session.id },
            { audience: groupAudience },
          );
        }
        hub.emit(
          { type: 'resource_deleted', resourceType: 'speakerGroup', resourceId: group.id },
          { audience: groupAudience },
        );
        memberIds.forEach((id, index) => {
          hub.emit(speakerChanged(id), {
            audience: store.mergeAudiences(memberAudiences[index]!, store.speakerAudience(id)),
          });
        });
        return HttpResponse.json<RemovalResult>({ stoppedSession }, { status: 200 });
      },
    ),
  ];
}
