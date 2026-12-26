import { useLayoutEffect, useRef } from 'react';
import { useParams } from 'react-router';
import { useMediaQuery } from '../../hooks/useMediaQuery';
import { SpeakerDetailPage } from './SpeakerDetailPage';
import { SpeakersPage } from './SpeakersPage';
import { SPLIT_QUERY } from './speakersSplitAddress';
import styles from './SpeakersSplitPage.module.css';

/**
 * /speakers and /speakers/:speakerId: two pages, or from 1280 px one with the list on the left and the chosen speaker
 * on the right (SK-32). Each part keeps its place in the tree, so a change of the width or of the speaker never
 * remounts the list, nor a resize the speaker with its open dialog.
 */
export function SpeakersSplitPage() {
  const { speakerId } = useParams<{ speakerId: string }>();
  const isWide = useMediaQuery(SPLIT_QUERY);
  const detailRef = useRef<HTMLDivElement>(null);

  // The focus stays in the list, so nothing else brings the head of the next speaker into view.
  useLayoutEffect(() => {
    if (detailRef.current) detailRef.current.scrollTop = 0;
  }, [speakerId]);

  return (
    <div className={styles.split}>
      {isWide || speakerId === undefined ? <SpeakersPage key="list" beside={isWide ? { speakerId } : undefined} /> : null}
      {speakerId === undefined ? null : (
        <div key="speaker" ref={detailRef} className={styles.speaker}>
          <SpeakerDetailPage isBesideList={isWide} />
        </div>
      )}
    </div>
  );
}
