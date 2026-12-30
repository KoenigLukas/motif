import { expectScreenPasses } from './axe';
import { expect, test } from './driver/fixtures';
import { gotoMocked } from './helpers';

// The Spotify page of the administration (FEAT-066) on the contract-checked mock. The receiver states, the failures
// and the server without the experiment: AdminSpotifyPage.test.tsx.

const SIZES = [
  { width: 1280, height: 800 },
  { width: 360, height: 740 },
];

// Verifies: FR-AUDIO-004
test('enter the key, show a room in Spotify, hide it, remove the key', async ({ page }) => {
  test.slow();
  await gotoMocked(page, '/admin/spotify?mockScenario=spotify');
  const save = page.getByRole('button', { name: 'Save key' });
  const patio = page.getByRole('switch', { name: 'Show room Patio in Spotify' });
  // The track is drawn over the switch's hidden input, so the press goes to its label.
  const patioRow = page.getByRole('listitem').filter({ has: patio });
  await expect(page.getByText('Your choice takes effect once a key is set.')).toBeVisible();
  await expectScreenPasses(page, '/admin/spotify without a key', () => expect(save).toBeVisible());

  for (const [index, size] of SIZES.entries()) {
    await page.setViewportSize(size);
    await page.getByLabel(/^Soloist key/).fill('example-key');
    await page.getByRole('checkbox', { name: /^I accept Spotify's terms/ }).press('Space');
    await save.click();
    await expect(page.getByText('Ready.', { exact: true })).toBeVisible();

    await patioRow.locator('label').click();
    await expect(patio).toBeChecked();
    await expect(patioRow).toContainText('Visible in Spotify');
    if (index === 0) {
      await expectScreenPasses(page, '/admin/spotify with a key', () => expect(patio).toBeChecked());
      await page.setViewportSize(size);
    }
    await patioRow.locator('label').click();
    await expect(patio).not.toBeChecked();

    await page.getByRole('button', { name: 'Remove key' }).click();
    const dialog = page.getByRole('alertdialog', { name: 'Remove the Soloist key?' });
    await dialog.getByRole('button', { name: 'Remove key' }).click();
    await expect(save).toBeVisible();
    await expect(page.getByLabel(/^Soloist key/)).toHaveValue('');
  }
});

// Verifies: FR-PLAY-007
test('open a playing Spotify session from the player bar, at desktop and phone size', async ({ page }) => {
  test.slow();
  for (const size of SIZES) {
    await page.setViewportSize(size);
    await gotoMocked(page, '/speakers?mockScenario=spotify-key');
    const bar = page.getByRole('region', { name: 'Now playing' });
    await bar.getByRole('button', { name: /^Deck: Paper Lanterns/ }).click();
    const listen = bar.getByRole('link', { name: 'Listen on Spotify: Paper Lanterns' });
    await expect(listen).toHaveAttribute('href', 'https://open.spotify.com/track/mockTrack0000000000001');
    await bar.locator('a[href^="/playback/"]').click();

    const main = page.getByRole('main');
    await expect(main.getByRole('link', { name: 'Listen on Spotify', exact: true })).toBeVisible();
    await expect(main.getByRole('img', { name: 'Spotify' }).first()).toBeVisible();
    const stop = main.getByRole('button', { name: /^Stop/ });
    await expectScreenPasses(page, `Playing a Spotify session at ${size.width}`, () => expect(stop).toBeVisible());
  }
});
