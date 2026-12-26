import { useEffect, useState } from 'react';

/** True while files from the computer are dragged over the window. A drop beside the drop zone does nothing. */
export function useFileDrag(isEnabled: boolean): boolean {
  const [isDragging, setIsDragging] = useState(false);
  useEffect(() => {
    if (!isEnabled) return undefined;
    const onEnter = (event: DragEvent) => {
      if (event.dataTransfer?.types.includes('Files')) setIsDragging(true);
    };
    const onLeave = (event: DragEvent) => {
      if (event.relatedTarget === null) setIsDragging(false);
    };
    const onOver = (event: DragEvent) => {
      // The zone answers for itself; elsewhere the browser would open the file in place of the page.
      if (event.defaultPrevented || !event.dataTransfer?.types.includes('Files')) return;
      event.preventDefault();
      event.dataTransfer.dropEffect = 'none';
    };
    const onEnd = () => setIsDragging(false);
    window.addEventListener('dragenter', onEnter);
    window.addEventListener('dragleave', onLeave);
    window.addEventListener('dragover', onOver);
    window.addEventListener('drop', onEnd);
    return () => {
      window.removeEventListener('dragenter', onEnter);
      window.removeEventListener('dragleave', onLeave);
      window.removeEventListener('dragover', onOver);
      window.removeEventListener('drop', onEnd);
      setIsDragging(false);
    };
  }, [isEnabled]);
  return isDragging;
}
