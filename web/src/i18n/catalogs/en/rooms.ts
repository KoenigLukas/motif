import type { AreaMessages } from '../../catalogTypes';

export const rooms = {
  // List (/rooms)
  'rooms.list.emptyAdminBody': 'Create a room.',
  'rooms.list.pendingSpeakers':
    '{count, plural, one {# speaker is} other {# speakers are}} waiting for approval',
  'rooms.list.reviewPending': 'Review',
  'rooms.list.clearSearch': 'Clear search',
  'rooms.list.created': 'Room {name} created.',
  'rooms.list.starting': 'Starting',

  'rooms.list.playAgainOn': 'Play again on {room}: {name}',

  // Shared by the create and edit dialogs
  'rooms.form.tooLong': 'Use at most {max} characters.',
  'rooms.form.nameEmpty': 'Enter a name.',
  'rooms.form.nameTaken': "A room called ''{name}'' already exists. Choose a different name.",
  'rooms.form.counter': '{count} of {max}',
  'rooms.create.title': 'Create room',
  'rooms.create.description': 'Name the room and choose its symbol. You add its speakers on the next screen.',
  'rooms.create.creating': 'Creating...',
  'rooms.edit.title': 'Edit details',
  'rooms.edit.description': 'Change the name, the description or the symbol of this room.',
  'rooms.edit.saving': 'Saving...',
  // Delete with typed changes, also for a speaker group
  'rooms.edit.unsaved': 'Your changes to {name} are not saved.',

  // Detail
  'rooms.detail.kicker': 'Room',
  'rooms.detail.titleNotFound': 'Page not found - motif',
  'rooms.detail.titleLoading': 'Rooms - motif',
  'rooms.detail.documentTitle': '{name} - Rooms - motif',
  'rooms.detail.goToRooms': 'Go to Home',
  'rooms.detail.renamed': 'Room renamed to {name}.',
  'rooms.detail.detailsSaved': 'Details of {name} saved.',
  'rooms.detail.loading': 'Loading room.',
  'rooms.detail.slowLoading': 'The room has not loaded yet.',
  'rooms.detail.roomPlan': 'Room plan',
  'rooms.detail.editPlan': 'Edit the room plan',
  'rooms.detail.drawPlan': 'Draw the plan',
  'rooms.detail.planFailed': 'The room plan could not be loaded.',
  'rooms.detail.quiet': 'Quiet',
  'rooms.detail.speakerMenu': 'More actions for {name}',

  // Delete room
  'rooms.delete.action': 'Delete room',
  'rooms.delete.deleting': 'Deleting...',
  'rooms.delete.dialogTitle': 'Delete room {name}?',
  'rooms.delete.playingStops':
    '{name} is playing. Its playback will be stopped for all its speakers, then the room will be deleted.',
  'rooms.delete.playingTogether':
    '{name} is playing together with {places}. The playback will be stopped everywhere, then the room will be deleted.',
  'rooms.delete.noSpeakersStops': '{name} has no speakers.',
  'rooms.delete.noSpeakersDeleted': '{name} has no speakers. {name} will be deleted.',
  'rooms.delete.accessRemoved': 'Access that was given on the room is removed.',
  'rooms.delete.willBeDeleted': '{name} will be deleted.',
  'rooms.delete.speakersNoRoom':
    '{count, plural, one {# speaker} other {# speakers}} will have no room.',
  'rooms.delete.speakersStay': 'The speakers stay in motif, and so do their other speaker groups.',
  'rooms.delete.memberOffline': "{name} is offline, so motif can't confirm that it stopped.",
  'rooms.delete.startedElsewhere':
    'Playback that was started elsewhere on its speakers is not stopped.',
  'rooms.delete.startedOnRoom': 'Playback that was started on another room is not stopped.',
  'rooms.delete.startedOnGroup':
    'Playback that was started on speaker group {groupName} is not stopped.',
  'rooms.delete.startedOnOther':
    'Playback that was started on a speaker or speaker group is not stopped.',
  'rooms.delete.deleted': 'Room {name} deleted.',
  'rooms.delete.deletedStopped': 'Room {name} deleted. Its playback was stopped.',
  'rooms.delete.warningTitle': 'Room {name} was deleted. Its playback was stopped.',
  'rooms.delete.unconfirmedOnline':
    "{name} didn't confirm that it stopped. It should go quiet by itself within about 35 seconds, but motif can't confirm that.",
  'rooms.delete.aSpeaker': 'A speaker',
  'rooms.delete.refused':
    '{name} was not deleted. {names} refused to stop, so the playback is kept as it is. Try again.',
  'rooms.delete.stopFailed':
    '{name} was not deleted. Its playback could not be stopped, so it is kept as it is. Try again.',

  // Room plan page
  'rooms.plan.title': 'Room plan',
  'rooms.plan.documentTitle': 'Room plan - {name} - motif',
  'rooms.plan.titleLoading': 'Room plan - motif',
  'rooms.plan.loading': 'Loading room plan.',
  'rooms.plan.slowLoading': 'The room plan has not loaded yet.',
  'rooms.plan.heading': 'Plan',
  'rooms.plan.changeSize': 'Change size',
  'rooms.plan.deletedElsewhere': 'The plan of {name} was deleted.',
  'rooms.plan.empty': '{name} has no room plan yet.',
  'rooms.plan.emptyBody': 'Create a plan to show where its speakers are.',
  'rooms.plan.create': 'Create plan',
  'rooms.plan.controlsFailed': 'Position controls could not load.',
  'rooms.plan.createdToast':
    '{cleared, plural, =0 {Plan of {name} created.} one {Plan of {name} created. # position was cleared.} other {Plan of {name} created. # positions were cleared.}}',
  'rooms.plan.resizedToast':
    '{cleared, plural, =0 {Plan of {name} resized.} one {Plan of {name} resized. # position was cleared.} other {Plan of {name} resized. # positions were cleared.}}',
  'rooms.plan.deletedToast': 'Plan of {name} deleted.',
  'rooms.plan.clearPosition': 'Clear position',

  // Units and measurements (numbers go through intl)
  'rooms.plan.unitMetres': 'm',
  'rooms.plan.sizeText': '{width} m wide, {height} m deep',
  'rooms.plan.sizeSentence': '{width} m wide and {height} m deep',
  'rooms.plan.positionText': '{x} m from the left, {y} m from the bottom',
  'rooms.plan.positionShort': 'Left {x} m, bottom {y} m',
  'rooms.plan.speakerCount': '{count, plural, one {# speaker} other {# speakers}}',
  'rooms.plan.planIs': 'The plan is {size}.',
  'rooms.plan.notANumber': 'Enter a number of metres, for example {example}.',
  'rooms.plan.edge.left': 'At the left edge.',
  'rooms.plan.edge.right': 'At the right edge.',
  'rooms.plan.edge.top': 'At the top edge.',
  'rooms.plan.edge.bottom': 'At the bottom edge.',

  // Drawing
  'rooms.plan.description':
    'Plan of {name}, {width} m wide and {height} m deep. {placed} of {total, plural, one {# speaker} other {# speakers}} placed.',
  'rooms.plan.markPlaying': 'Playing',
  'rooms.plan.markInUse': 'In use',

  // Speaker list under the plan
  'rooms.plan.speakersHeading': 'Speakers ({count})',
  'rooms.plan.noMembers': 'No speakers in this room yet.',
  'rooms.plan.goToRoom': 'Go to {name}',

  // Moving speakers
  'rooms.plan.notPlaced': 'Not placed',
  'rooms.plan.exactPosition': 'Exact position',
  'rooms.plan.saving': 'Saving',
  'rooms.plan.unsaved': 'Not saved',
  'rooms.plan.undo': 'Undo',
  'rooms.plan.undone': 'Undone. {name} is back at {position}.',
  'rooms.plan.undoneNone': 'Undone. {name} is not on the plan.',
  'rooms.plan.failed': '{name}: {reason}',
  'rooms.plan.hint':
    'Tap the plan to put {name} there, or use the arrow keys and press Enter.',
  'rooms.plan.help':
    'Press to select. Then tap the plan, or use the arrow keys, with Shift for 1 m, and press Enter to save. Escape goes back.',

  // Delete plan
  'rooms.plan.deleteAction': 'Delete plan',
  'rooms.plan.deleting': 'Deleting...',
  'rooms.plan.deleteTitle': 'Delete the plan of {name}?',
  'rooms.plan.deleteText':
    '{count, plural, =0 {The plan is removed. No speaker is placed on it.} one {The plan and the position of 1 speaker are removed. The speaker stays in {roomName}.} other {The plan and the positions of # speakers are removed. The speakers stay in {roomName}.}}',

  // Position dialog
  'rooms.plan.position.title': 'Position of {name}',
  'rooms.plan.position.left': 'From the left, in metres',
  'rooms.plan.position.bottom': 'From the bottom, in metres',
  'rooms.plan.position.outOfRange': 'Use a value from 0 m to {max} m.',

  // Size dialog
  'rooms.plan.size.createTitle': 'Create plan for {name}',
  'rooms.plan.size.changeTitle': 'Change size of the plan',
  'rooms.plan.size.help':
    'From {min} m to {max} m. The plan is a plain rectangle, seen from above.',
  'rooms.plan.size.range': 'Use a size from {min} m to {max} m.',
  'rooms.plan.size.width': 'Width in metres',
  'rooms.plan.size.depth': 'Depth in metres',
  'rooms.plan.size.enterWidth': 'Enter the width.',
  'rooms.plan.size.enterDepth': 'Enter the depth.',
  'rooms.plan.size.nowIs': 'The plan is now {size}.',
  'rooms.plan.size.shrinkTitle': 'Make the plan smaller?',
  'rooms.plan.size.shrinkText':
    '{count, plural, one {1 speaker is outside the new size: {names}. Its position will be cleared. It stays in {roomName}.} other {# speakers are outside the new size: {names}. Their positions will be cleared. They stay in {roomName}.}}',

  // Placing mode
  'rooms.plan.placing.at': '{name}: {position}.',
  'rooms.plan.placing.placed': '{name} placed, {position}.',
  'rooms.plan.placing.cancelled': '{name} stays where it was. Nothing was changed.',
  'rooms.plan.placing.cleared': 'Position of {name} cleared. {name} stays in {roomName}.',
  'rooms.plan.placing.leftRoom': '{name} is no longer in {roomName}. Its position was cleared.',
  'rooms.plan.placing.movedInside':
    'The plan is now {size}. The preview of {name} was moved inside it: {position}.',
  'rooms.plan.placing.movedElsewhere': 'Someone else moved {name}. Saving puts it where you chose.',
  'rooms.plan.placing.reloadPlan': 'Reload the plan.',
  'rooms.plan.placing.forbidden':
    "You can't move {speakerName} on this plan. You need to be allowed to manage both {speakerName} and {roomName}.",
  'rooms.plan.placing.outside':
    'That point is outside the plan, which is now {size}. Choose a point inside it.',
} satisfies AreaMessages<'rooms'>;
