import type { AreaMessages } from '../../catalogTypes';

export const speakerGroups = {
  // List
  'speakerGroups.list.created': 'Speaker group {name} created.',

  // Detail
  'speakerGroups.detail.kicker': 'Speaker group',
  'speakerGroups.detail.notFoundTitle': 'Page not found - motif',
  'speakerGroups.detail.docTitle': '{name} - Speaker groups - motif',
  'speakerGroups.detail.listDocTitle': 'Speaker groups - motif',
  'speakerGroups.detail.loadingStatus': 'Loading speaker group.',
  'speakerGroups.detail.slowLoad': 'The speaker group has not loaded yet.',
  'speakerGroups.detail.renamed': 'Speaker group renamed to {name}.',
  'speakerGroups.detail.detailsSaved': 'Details of {name} saved.',

  // Create dialog
  'speakerGroups.create.title': 'Create speaker group',
  'speakerGroups.create.descriptionAdmin':
    'Name the speaker group and choose its symbol. You may choose its speakers now or add them later.',
  'speakerGroups.create.descriptionUser': 'Name the speaker group and choose its symbol and its speakers.',
  'speakerGroups.create.creating': 'Creating...',
  'speakerGroups.create.forbidden':
    "You can't create a speaker group from these speakers. You need to be allowed to manage every speaker you add.",
  'speakerGroups.create.speakerGone': 'A speaker you chose is no longer available. Choose again.',
  'speakerGroups.create.noLongerOffered':
    '{count, plural, one {# speaker is} other {# speakers are}} no longer offered.',
  'speakerGroups.create.chooseOne': 'Choose at least one speaker.',
  'speakerGroups.create.speakersLoadFailed': 'The speakers could not be loaded.',
  'speakerGroups.create.loadingSpeakers': 'Loading speakers.',
  'speakerGroups.create.slowSpeakers': 'The speakers have not loaded yet.',
  'speakerGroups.create.pickerLabelAdmin': 'Speakers (optional for administrators)',
  'speakerGroups.create.pickerLabelUser': 'Speakers you can manage',
  'speakerGroups.create.pickerSearch': 'Search speakers',
  'speakerGroups.create.pickerEmpty': 'No speakers that you can manage.',

  // Shared by the create and edit dialogs
  'speakerGroups.form.nameTooLong': 'Use at most {max} characters.',
  'speakerGroups.form.nameEmpty': 'Enter a name.',
  'speakerGroups.form.descriptionTooLong': 'Use at most {max} characters.',
  'speakerGroups.form.nameTaken':
    "A speaker group called ''{name}'' already exists. Choose a different name.",
  'speakerGroups.form.name': 'Name',
  'speakerGroups.form.description': 'Description',
  'speakerGroups.form.descriptionCount': '{count} of {max}',

  // Edit dialog
  'speakerGroups.edit.title': 'Edit details',
  'speakerGroups.edit.description': 'Change the name, the description or the symbol of this speaker group.',
  'speakerGroups.edit.saving': 'Saving...',

  // Delete
  'speakerGroups.delete.heading': 'Delete speaker group',
  'speakerGroups.delete.dialogTitle': 'Delete speaker group {name}?',
  'speakerGroups.delete.deleting': 'Deleting...',
  'speakerGroups.delete.unknownSpeaker': 'A speaker',
  'speakerGroups.delete.playingStop':
    '{name} is playing. Its playback will be stopped, then the speaker group will be deleted.',
  'speakerGroups.delete.playingTogether':
    '{name} is playing together with {places}. The playback will be stopped everywhere, then the speaker group will be deleted.',
  'speakerGroups.delete.willDelete': '{name} will be deleted.',
  'speakerGroups.delete.noSpeakers': '{name} has no speakers.',
  'speakerGroups.delete.speakersStay':
    '{count, plural, one {Its 1 speaker stays in motif and stays in its room.} other {Its # speakers stay in motif and stay in their rooms.}}',
  'speakerGroups.delete.accessLost':
    'People who can play them only through {name} will no longer be able to.',
  'speakerGroups.delete.memberOffline': "{name} is offline, so motif can't confirm that it stopped.",
  'speakerGroups.delete.startedElsewhere':
    'Playback that was started elsewhere on its speakers is not stopped.',
  'speakerGroups.delete.startedOnOtherGroup':
    'Playback that was started on another speaker group is not stopped.',
  'speakerGroups.delete.startedOnRoomOrSpeaker':
    'Playback that was started on a room or a speaker is not stopped.',
  'speakerGroups.delete.toastDeleted': 'Speaker group {name} deleted.',
  'speakerGroups.delete.toastDeletedStopped':
    'Speaker group {name} deleted. Its playback was stopped.',
  'speakerGroups.delete.warningTitle': 'Speaker group {name} was deleted.',
  'speakerGroups.delete.warningNoConfirm':
    "{name} didn't confirm that it stopped. It should go quiet by itself within about 35 seconds, but motif can't confirm that.",
  'speakerGroups.delete.refused':
    '{group} was not deleted. {names} refused to stop, so the playback is kept as it is. Try again.',
  'speakerGroups.delete.stopFailed':
    '{group} was not deleted. Its playback could not be stopped, so it is kept as it is. Try again.',
} satisfies AreaMessages<'speakerGroups'>;
