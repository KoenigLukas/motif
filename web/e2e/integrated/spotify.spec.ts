import { expect, test } from '../driver/fixtures';
import { nowPlaying, playerOnPage } from '../playbackHelpers';

// Verifies: FR-AUDIO-004
// Verifies: FR-APP-016
// Verifies: FR-PLAY-007
test('@integrated Spotify: set the key, show a speaker, play to it, a user stops it', async ({ page, browser, driver }) => {
  test.skip(driver.kind === 'mock', 'The Spotify service and its phones exist only on the stack.');
  test.slow();
  await driver.waitUntilReady();
  const admin = await driver.createUser({ role: 'admin' });
  const node = await driver.createNode();
  const speaker = await driver.adoptNode(admin, node, { name: `Spotify ${node.simId.slice(-8)}` });
  await driver.waitOnline(speaker);
  const listener = await driver.createUser();
  await driver.grant({ subject: { user: listener }, resource: { speakerId: speaker.id }, right: 'use' });
  const spotify = driver.fakeSpotify();

  await driver.signIn(page, admin);
  await page.goto('/admin/spotify');
  await page.getByLabel(/^Soloist key/).fill('any-text-is-a-key');
  await page.getByRole('checkbox', { name: /^I accept Spotify's terms/ }).press('Space');
  await page.getByRole('button', { name: 'Save key' }).click();
  await expect(page.getByText('Ready.', { exact: true })).toBeVisible();

  // The track is drawn over the switch's hidden input, so the press goes to its label.
  const visibility = page.getByRole('switch', { name: `Show speaker ${speaker.name} in Spotify` });
  const row = page.getByRole('listitem').filter({ has: visibility });
  await row.locator('label').click();
  await expect(visibility).toBeChecked();
  await expect(row).toContainText('Visible in Spotify', { timeout: 30_000 });

  // A phone chooses the speaker and plays.
  await expect.poll(() => spotify.device(speaker.name), { timeout: 30_000 }).toBeDefined();
  await spotify.connect(speaker.name, 'A');
  await spotify.play(speaker.name);

  const listening = await browser.newContext();
  try {
    const user = await listening.newPage();
    await driver.signIn(user, listener);
    // The user may use this speaker only, so the bar holds this playback.
    await nowPlaying(user)
      .getByRole('link', { name: new RegExp(speaker.name) })
      .click();
    const player = playerOnPage(user);
    await expect(player.getByText('Song of A', { exact: true })).toBeVisible();
    await expect(player.getByText('Artist A', { exact: true })).toBeVisible();
    await expect(player.getByRole('img', { name: 'Spotify' })).toBeVisible();
    await expect(player.getByRole('link', { name: 'Listen on Spotify', exact: true })).toHaveAttribute(
      'href',
      /^https:\/\/open\.spotify\.com\/track\//,
    );
    const cover = user.getByRole('main').locator('[data-spotify-cover] img[src*="/covers/"]');
    await expect(cover).toBeVisible();
    await expect
      .poll(() => cover.evaluate((img: HTMLImageElement) => img.naturalWidth), { message: 'the cover is loaded' })
      .toBeGreaterThan(0);

    // The keys control Spotify.
    await player.getByRole('button', { name: /^Pause/ }).click();
    await player.getByRole('button', { name: /^Resume/ }).click();
    await expect(player.getByRole('button', { name: /^Pause/ })).toBeVisible();
    await player.getByRole('button', { name: /^Next/ }).click();
    await expect(player.getByText('Next song', { exact: true })).toBeVisible();

    await user.getByRole('main').getByRole('button', { name: /^Stop/ }).click();
    await expect(player.getByText('Next song', { exact: true })).toHaveCount(0);
    // Stop signs the phone out, so it does not start again by itself.
    await expect
      .poll(async () => (await spotify.device(speaker.name))?.signedIn, { timeout: 30_000 })
      .toBe(false);
  } finally {
    await listening.close();
  }
});
