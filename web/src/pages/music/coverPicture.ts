/** Large enough for the player on a big screen, small enough to load at once. */
const LONGEST = 1600;

/** Any picture the browser can show as the `cover.jpg` of a folder; null when it can show none. */
export async function coverPicture(file: Blob): Promise<File | null> {
  try {
    const picture = await createImageBitmap(file);
    const scale = Math.min(1, LONGEST / Math.max(picture.width, picture.height));
    const canvas = document.createElement('canvas');
    canvas.width = Math.max(1, Math.round(picture.width * scale));
    canvas.height = Math.max(1, Math.round(picture.height * scale));
    canvas.getContext('2d')?.drawImage(picture, 0, 0, canvas.width, canvas.height);
    picture.close();
    const blob = await new Promise<Blob | null>((resolve) => canvas.toBlob(resolve, 'image/jpeg', 0.9));
    return blob && new File([blob], 'cover.jpg', { type: 'image/jpeg' });
  } catch {
    return null;
  }
}
