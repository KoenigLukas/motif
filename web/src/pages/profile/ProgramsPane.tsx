import { useIntl } from 'react-intl';
import { callApi, type MotifApiClient, type Schemas } from '../../api';
import { Button, ConfirmDialog, EntityIcon, SectionPane, SettingRow, SettingRows } from '../../components';
import { useLiveRead } from '../../hooks/useLiveRead';
import { useResource } from '../../hooks/useResource';
import { ErrorNotice } from './ErrorNotice';
import { WHEN } from './profileText';
import styles from './Profile.module.css';
import { useRereadOnReturn, useRowRemoval } from './useRowRemoval';

/**
 * "Connected programs" (FR-AUTH-017, FR-APP-005): the programs that hold a device token of the
 * caller, with Remove. The pane is not there while the list is empty or loading. No stream event
 * names a device token, so it re-reads on `resync` and when the window comes back. A program names
 * itself: its name is shown as text only.
 */
export function ProgramsPane({ api }: { readonly api: MotifApiClient }) {
  const intl = useIntl();
  const resource = useResource(async (signal) => {
    const result = await callApi(() => api.client.GET('/me/device-tokens', { signal }));
    return result.ok ? { ...result, data: result.data.items } : result;
  });
  const { refresh } = resource;
  const live = useLiveRead({ resourceTypes: [], read: refresh });
  useRereadOnReturn(refresh);
  const { asked, ask, cancel, confirm, dialogError, isConfirming, gone, headingRef, noticeRef } =
    useRowRemoval<Schemas['DeviceToken']>({
      refresh,
      send: (program) =>
        callApi(() =>
          api.client.DELETE('/me/device-tokens/{deviceTokenId}', { params: { path: { deviceTokenId: program.id } } }),
        ),
      removedText: intl.formatMessage({ id: 'profile.programs.removed' }),
    });

  const items = resource.state.status === 'ready' ? resource.state.data : [];
  const isShown = resource.state.status === 'error' || items.length > 0 || gone !== null;
  const title = intl.formatMessage({ id: 'profile.programs.title' });

  return (
    <>
      {isShown ? (
        <SectionPane title={title} headingRef={headingRef} headingId="profile-programs">
          {gone ? (
            <ErrorNotice
              ref={noticeRef}
              error={gone}
              variant="info"
              title={intl.formatMessage({ id: 'profile.programs.alreadyRemoved' })}
            />
          ) : null}
          {live.failure && resource.state.status === 'ready' ? (
            <ErrorNotice error={live.failure} onRetry={live.retry} />
          ) : null}
          {resource.state.status === 'error' ? (
            <ErrorNotice error={resource.state.error} onRetry={resource.retry} fills />
          ) : null}
          {items.length > 0 ? (
            <>
              <p className={styles.soft}>{intl.formatMessage({ id: 'profile.programs.note' })}</p>
              <SettingRows label={title}>
                {items.map((program) => (
                  <SettingRow
                    key={program.id}
                    lead={<EntityIcon kind="session" />}
                    leadTile
                    title={program.name}
                    note={intl.formatMessage(
                      { id: 'profile.programs.times' },
                      {
                        connected: intl.formatDate(program.createdAt, WHEN),
                        used: intl.formatDate(program.lastUsedAt, WHEN),
                      },
                    )}
                    end={
                      <Button
                        variant="secondary"
                        aria-label={intl.formatMessage({ id: 'profile.programs.removeNamed' }, { name: program.name })}
                        onPress={() => ask(program)}
                      >
                        {intl.formatMessage({ id: 'profile.programs.remove' })}
                      </Button>
                    }
                  />
                ))}
              </SettingRows>
            </>
          ) : null}
        </SectionPane>
      ) : null}
      <ConfirmDialog
        isOpen={asked !== null}
        title={asked ? intl.formatMessage({ id: 'profile.programs.removeTitle' }, { name: asked.name }) : ''}
        description={asked ? intl.formatMessage({ id: 'profile.programs.removeBody' }, { name: asked.name }) : ''}
        confirmLabel={intl.formatMessage({ id: 'profile.programs.remove' })}
        isConfirming={isConfirming}
        error={dialogError}
        onConfirm={() => void confirm()}
        onCancel={cancel}
      />
    </>
  );
}
