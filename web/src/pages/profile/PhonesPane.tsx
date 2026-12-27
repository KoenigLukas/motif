import { useIntl, type IntlShape } from 'react-intl';
import { callApi, readRememberedPhones, type MotifApiClient, type RememberedPhone } from '../../api';
import {
  Button,
  ConfirmDialog,
  EntityIcon,
  SectionPane,
  SettingRow,
  SettingRows,
  SkeletonList,
} from '../../components';
import { ErrorNotice } from './ErrorNotice';
import { WHEN } from './profileText';
import styles from './Profile.module.css';
import { useLiveRead } from '../../hooks/useLiveRead';
import { useResource } from '../../hooks/useResource';
import { useRereadOnReturn, useRowRemoval } from './useRowRemoval';

function phoneName(intl: IntlShape, phone: RememberedPhone): string {
  return phone.name ?? intl.formatMessage({ id: 'profile.phones.unnamed' });
}

export interface PhonesPaneProps {
  readonly api: MotifApiClient;
  readonly meId: string;
}

/**
 * "Phones" (FR-AUDIO-024): the phones remembered for the caller, one row per phone and speaker, with
 * Remove. No stream event names a phone, so the pane re-reads when the window comes back.
 */
export function PhonesPane({ api, meId }: PhonesPaneProps) {
  const intl = useIntl();
  const resource = useResource((signal) => readRememberedPhones(api, signal));
  const { refresh } = resource;
  const items = resource.state.status === 'ready' ? resource.state.data : [];
  // A speaker's name, or whether the caller may see it, can change.
  const live = useLiveRead({
    resourceTypes: ['speaker', 'rights'],
    match: (event) =>
      event.resourceType === 'rights'
        ? event.resourceId === meId
        : items.some((phone) => phone.speaker?.id === event.resourceId),
    read: refresh,
  });
  useRereadOnReturn(refresh);
  const { asked, ask, cancel, confirm, dialogError, isConfirming, gone, headingRef, noticeRef } =
    useRowRemoval<RememberedPhone>({
      refresh,
      send: (phone) =>
        callApi(() => api.client.DELETE('/me/bluetooth-phones/{phoneId}', { params: { path: { phoneId: phone.id } } })),
      removedText: intl.formatMessage({ id: 'profile.phones.removed' }),
    });

  const title = intl.formatMessage({ id: 'profile.phones.title' });

  let content;
  if (resource.state.status === 'loading') {
    content = <SkeletonList statusText={intl.formatMessage({ id: 'profile.phones.loading' })} rows={2} />;
  } else if (resource.state.status === 'error') {
    content = <ErrorNotice error={resource.state.error} onRetry={resource.retry} fills />;
  } else if (items.length === 0) {
    content = <p className={styles.soft}>{intl.formatMessage({ id: 'profile.phones.empty' })}</p>;
  } else {
    content = (
      <SettingRows label={title}>
        {items.map((phone) => {
          const name = phoneName(intl, phone);
          const time = intl.formatDate(phone.lastUsedAt, WHEN);
          return (
            <SettingRow
              key={phone.id}
              lead={<EntityIcon kind="bluetooth" />}
              leadTile
              title={name}
              note={
                phone.speaker
                  ? intl.formatMessage({ id: 'profile.phones.usedOn' }, { speaker: phone.speaker.name, time })
                  : intl.formatMessage({ id: 'profile.phones.used' }, { time })
              }
              end={
                <Button
                  variant="secondary"
                  aria-label={
                    phone.speaker
                      ? intl.formatMessage({ id: 'profile.phones.removeFrom' }, { name, speaker: phone.speaker.name })
                      : intl.formatMessage({ id: 'profile.phones.removeNamed' }, { name })
                  }
                  onPress={() => ask(phone)}
                >
                  {intl.formatMessage({ id: 'profile.phones.remove' })}
                </Button>
              }
            />
          );
        })}
      </SettingRows>
    );
  }

  return (
    <>
      <SectionPane title={title} headingRef={headingRef} headingId="profile-phones">
        {gone ? (
          <ErrorNotice
            ref={noticeRef}
            error={gone}
            variant="info"
            title={intl.formatMessage({ id: 'profile.phones.alreadyRemoved' })}
          />
        ) : null}
        {live.failure && resource.state.status === 'ready' ? (
          <ErrorNotice error={live.failure} onRetry={live.retry} />
        ) : null}
        {content}
      </SectionPane>
      <ConfirmDialog
        isOpen={asked !== null}
        title={asked ? intl.formatMessage({ id: 'profile.phones.removeTitle' }, { name: phoneName(intl, asked) }) : ''}
        description={
          asked?.speaker
            ? intl.formatMessage({ id: 'profile.phones.removeBodyOn' }, { speaker: asked.speaker.name })
            : intl.formatMessage({ id: 'profile.phones.removeBody' })
        }
        confirmLabel={intl.formatMessage({ id: 'profile.phones.remove' })}
        isConfirming={isConfirming}
        error={dialogError}
        onConfirm={() => void confirm()}
        onCancel={cancel}
      />
    </>
  );
}
