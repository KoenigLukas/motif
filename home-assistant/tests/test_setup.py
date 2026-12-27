"""Setting motif up, and what happens when the sign-in no longer works."""

import asyncio

from conftest import HomeAssistant, announced, sign_in
from fake_motif import ALBUM, LIBRARY, PASSWORD, FakeMotif
import pytest

FOLDER = {
    "media_content_id": f"motif://library/{LIBRARY}/{ALBUM}",
    "media_content_type": "music",
}


# Verifies: FR-AUTH-003 (the password goes only to the confirmed server)
async def test_set_up_confirms_the_certificate_before_the_password(
    empty_ha: HomeAssistant, motif: FakeMotif
) -> None:
    flow = await empty_ha.start_flow()
    assert flow["step_id"] == "user"

    flow = await empty_ha.submit(flow, **sign_in(motif))
    assert flow["step_id"] == "certificate"
    assert not flow["errors"]
    shown = flow["description_placeholders"]["fingerprint"]
    assert shown.replace(":", "").lower() == motif.fingerprint
    assert flow["description_placeholders"]["line"] == "home certificate authority"

    # Showing the form once more is no consent.
    flow = await empty_ha.show_again(flow)
    assert flow["step_id"] == "certificate"
    assert motif.passwords_seen == []

    assert (await empty_ha.submit(flow))["type"] == "create_entry"
    players = await empty_ha.until(lambda players: len(players) == 3)
    assert set(players) == {"living_room", "kitchen", "bedroom"}
    # The password was needed once and is stored nowhere.
    assert motif.passwords_seen == [PASSWORD]
    assert list(motif.tokens.values()) == ["Home Assistant"]
    assert PASSWORD not in await empty_ha.stored()


@pytest.mark.parametrize(
    ("values", "error"),
    [
        ({"url": "http://localhost"}, {"url": "invalid_url"}),
        ({"url": "https://localhost:1"}, {"base": "cannot_connect"}),
    ],
)
# Verifies: FR-APP-006
async def test_set_up_names_an_address_that_does_not_work(
    empty_ha: HomeAssistant,
    motif: FakeMotif,
    values: dict[str, str],
    error: dict[str, str],
) -> None:
    flow = await empty_ha.start_flow()
    flow = await empty_ha.submit(flow, **sign_in(motif, **values))
    assert (flow["step_id"], flow["errors"]) == ("user", error)


# Verifies: FR-AUTH-003, FR-APP-006
async def test_set_up_returns_to_the_form_after_a_refused_sign_in(
    empty_ha: HomeAssistant, motif: FakeMotif
) -> None:
    motif.public_origin = "https://motif.example"
    flow = await empty_ha.start_flow()
    flow = await empty_ha.submit(flow, **sign_in(motif, password="wrong"))
    flow = await empty_ha.submit(flow)
    assert (flow["step_id"], flow["errors"]) == ("user", {"base": "wrong_address"})

    motif.public_origin = None
    flow = await empty_ha.submit(flow, **sign_in(motif, password="wrong"))
    assert (flow["step_id"], flow["errors"]) == ("user", {"base": "invalid_auth"})

    # The certificate stays confirmed.
    flow = await empty_ha.submit(flow, **sign_in(motif))
    assert flow["type"] == "create_entry"


# Verifies: FR-AUTH-003
async def test_a_certificate_swapped_during_the_comparison_is_shown_again(
    empty_ha: HomeAssistant, motif: FakeMotif
) -> None:
    flow = await empty_ha.submit(await empty_ha.start_flow(), **sign_in(motif))
    await motif.stop()
    motif.new_authority()
    await motif.start()

    flow = await empty_ha.submit(flow)
    assert flow["step_id"] == "certificate"
    assert flow["errors"] == {"base": "certificate_changed"}
    shown = flow["description_placeholders"]["fingerprint"]
    assert shown.replace(":", "").lower() == motif.fingerprint
    assert motif.passwords_seen == []


# Verifies: FR-AUTH-003
async def test_a_certificate_that_was_only_shown_is_not_confirmed(
    empty_ha: HomeAssistant, motif: FakeMotif
) -> None:
    flow = await empty_ha.submit(await empty_ha.start_flow(), **sign_in(motif))
    assert flow["step_id"] == "certificate"
    # The page is loaded again while the server is away: back to the first form.
    await motif.stop()
    flow = await empty_ha.show_again(flow)
    assert flow["step_id"] == "user"
    await motif.start()

    flow = await empty_ha.submit(flow, **sign_in(motif))
    assert flow["step_id"] == "certificate"
    assert motif.passwords_seen == []


# Verifies: FR-AUTH-003
async def test_a_renewed_certificate_of_the_same_authority_needs_nobody(
    ha: HomeAssistant, motif: FakeMotif
) -> None:
    await motif.stop()
    motif.renew_certificate()
    await motif.start()
    await ha.call("play_media", "kitchen", **FOLDER)
    await ha.until(lambda players: players["kitchen"]["state"] == "playing")
    assert not await ha.flows(motif)


@pytest.mark.parametrize("chain", ["none", "other name", "forged"])
# Verifies: FR-AUTH-003
async def test_a_certificate_nobody_vouches_for_is_confirmed_itself(
    empty_ha: HomeAssistant, motif: FakeMotif, chain: str
) -> None:
    await motif.stop()
    if chain == "other name":
        # The authority may not vouch for this address, only for another one.
        motif.renew_certificate("motif.local")
    else:
        # Somebody else's server can send motif's authority along, as it is public.
        motif.self_signed(forged=chain == "forged")
    await motif.start()
    flow = await empty_ha.submit(await empty_ha.start_flow(), **sign_in(motif))
    shown = flow["description_placeholders"]["fingerprint"]
    assert shown.replace(":", "").lower() == motif.certificate

    assert (await empty_ha.submit(flow))["type"] == "create_entry"
    await empty_ha.until(lambda players: players["kitchen"]["state"] == "idle")
    # Any other one is refused, also from the same authority.
    seen = len(motif.passwords_seen)
    await motif.stop()
    motif.renew_certificate("motif.local")
    await motif.start()
    assert (await empty_ha.open_flow(motif))["step_id"] == "reauth_confirm"
    assert len(motif.passwords_seen) == seen


# Verifies: FR-AUTH-003
async def test_a_second_window_cannot_change_what_the_first_one_confirms(
    empty_ha: HomeAssistant, motif: FakeMotif
) -> None:
    first = await empty_ha.submit(await empty_ha.start_flow(), **sign_in(motif))
    await motif.stop()
    motif.new_authority()
    await motif.start()
    second = await empty_ha.show_again(first)
    assert second["step_id"] == "user"
    assert second["errors"] == {"base": "certificate_changed"}
    with pytest.raises(AssertionError, match="required key not provided"):
        await empty_ha.submit(first)
    assert motif.passwords_seen == []


# Verifies: FR-AUTH-003
async def test_the_same_server_is_set_up_once(
    ha: HomeAssistant, motif: FakeMotif
) -> None:
    flow = await ha.submit(await ha.start_flow(), **sign_in(motif))
    assert flow["reason"] == "already_configured"
    assert motif.sign_ins == 1


# Verifies: FR-AUTH-017
async def test_a_removed_program_asks_for_a_new_sign_in(
    ha: HomeAssistant, motif: FakeMotif
) -> None:
    motif.remove_programs()
    flow = await ha.open_flow(motif)
    assert flow["step_id"] == "reauth_confirm"
    await ha.until(lambda players: players["kitchen"]["state"] == "unavailable")
    assert motif.passwords_seen == [PASSWORD]

    flow = await ha.submit(flow, **sign_in(motif))
    assert flow["reason"] == "reauth_successful"
    await ha.until(lambda players: players["kitchen"]["state"] == "idle")


# Verifies: FR-AUTH-017
async def test_a_stored_password_is_swapped_for_a_token_once_motif_knows_them(
    ha: HomeAssistant, motif: FakeMotif
) -> None:
    motif.outdated = True
    motif.tokens.clear()
    await ha.age_entry(password=PASSWORD)
    assert (await ha.entries())[0]["state"] == "setup_retry"
    assert "too old" in (await ha.entries())[0]["reason"]

    motif.outdated = False
    await ha.reload()
    await ha.until(lambda players: players["kitchen"]["state"] == "idle")
    assert len(motif.tokens) == 1
    assert PASSWORD not in await ha.stored()


# Verifies: FR-DISC-008, FR-AUTH-003
async def test_an_announced_server_is_offered_with_its_address(
    empty_ha: HomeAssistant, motif: FakeMotif
) -> None:
    # A name that only the announcement resolves, as motif.local does.
    motif.host = "motif-test.local"
    await motif.stop()
    motif.renew_certificate(motif.host)
    await motif.start()
    async with announced(motif.url):
        flow = await empty_ha.open_flow(motif)
        assert flow["step_id"] == "discovery"
        assert flow["description_placeholders"]["url"] == motif.url
        values = sign_in(motif)
        del values["url"]
        flow = await empty_ha.submit(flow, **values)
        # An announcement proves nothing: the certificate is still compared.
        assert flow["step_id"] == "certificate"
        assert motif.passwords_seen == []
        assert (await empty_ha.submit(flow))["type"] == "create_entry"

    # Found again, it is not offered again.
    async with announced(motif.url, name="again"):
        await asyncio.sleep(2)
        assert not await empty_ha.flows(motif)


# Verifies: FR-DISC-008
async def test_a_typed_address_works_while_the_offer_is_open(
    empty_ha: HomeAssistant, motif: FakeMotif
) -> None:
    async with announced(motif.url):
        await empty_ha.open_flow(motif)
        await empty_ha.set_up(motif)
        assert not await empty_ha.flows(motif)


@pytest.mark.parametrize("change", ["authority", "forged", "other name"])
# Verifies: FR-AUTH-003
async def test_another_certificate_gets_no_password(
    ha: HomeAssistant, motif: FakeMotif, change: str
) -> None:
    seen = len(motif.passwords_seen)
    await motif.stop()
    if change == "authority":
        motif.new_authority()
    elif change == "forged":
        motif.self_signed(forged=True)
    else:
        motif.renew_certificate("motif.local")
    await motif.start()

    flow = await ha.open_flow(motif)
    assert flow["step_id"] == "reauth_confirm"
    flow = await ha.submit(flow, **sign_in(motif))
    assert flow["step_id"] == "certificate"
    assert flow["errors"] == {"base": "certificate_changed"}
    assert len(motif.passwords_seen) == seen

    assert (await ha.submit(flow))["reason"] == "reauth_successful"
    await ha.until(lambda players: players["kitchen"]["state"] == "idle")
    assert len(motif.tokens) == 1


@pytest.mark.parametrize("loaded", [True, False])
# Verifies: FR-AUTH-017
async def test_another_server_never_sees_the_former_token(
    ha: HomeAssistant, motif: FakeMotif, loaded: bool
) -> None:
    former = set(motif.tokens)
    other = FakeMotif()
    await other.start()
    try:
        if not loaded:
            await motif.stop()
            await ha.reload()
            assert (await ha.entries())[0]["state"] == "setup_retry"
            await motif.start()
        entry = (await ha.entries())[0]
        flow = await ha.start_flow(entry_id=entry["entry_id"])
        flow = await ha.submit(flow, **sign_in(other))
        assert (await ha.submit(flow))["reason"] == "reconfigure_successful"
        await ha.until(lambda players: players["kitchen"]["state"] == "idle")
        assert len(other.tokens) == 1
        assert not former & other.tokens_seen
        assert not motif.tokens
        await ha.clean_up()
    finally:
        await other.stop()
    assert not other.violations


# Verifies: FR-AUTH-003
async def test_the_address_can_be_changed(ha: HomeAssistant, motif: FakeMotif) -> None:
    await motif.stop()
    motif.port = 0
    await motif.start()

    entry = (await ha.entries())[0]
    flow = await ha.start_flow(entry_id=entry["entry_id"])
    assert flow["step_id"] == "reconfigure"
    # The confirmation counts for the address it was given for.
    flow = await ha.submit(flow, **sign_in(motif))
    assert flow["step_id"] == "certificate"
    assert (await ha.submit(flow))["reason"] == "reconfigure_successful"
    await ha.until(lambda players: players["kitchen"]["state"] == "idle")
    assert len(await ha.entries()) == 1
    # The token that the new one replaced was given back.
    assert len(motif.tokens) == 1
