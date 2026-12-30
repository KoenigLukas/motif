import { act, cleanup, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it } from 'vitest';
import { Link as RouterLink, useLocation, useNavigate } from 'react-router';
import { TestRouter, testRouter } from '../test/router';
import { BackLink } from './BackLink';
import { AS_LEFT, VisitProvider, useCameFrom, useKeptQuery } from './visits';

afterEach(cleanup);

const SPEAKER = '/speakers/radio';

function Pages() {
  const { pathname } = useLocation();
  const navigate = useNavigate();
  const fromKitchen = useCameFrom(SPEAKER, '/rooms/kitchen');
  return (
    <>
      <p>{pathname}</p>
      {pathname.startsWith(SPEAKER) ? <BackLink {...(fromKitchen ? { to: '/rooms/kitchen', label: 'Kitchen' } : { to: '/speakers', label: 'Speakers' })} /> : null}
      <RouterLink to="/rooms/kitchen/plan">plan</RouterLink>
      <RouterLink to="/rooms/kitchenette">other room</RouterLink>
      <RouterLink to={SPEAKER}>speaker</RouterLink>
      <RouterLink to={`${SPEAKER}/logs`}>logs</RouterLink>
      <button type="button" onClick={() => void navigate(-1)}>history back</button>
    </>
  );
}

const open = (at: string) => render(<TestRouter initialEntries={[at]}><VisitProvider><Pages /></VisitProvider></TestRouter>);
const press = (name: string) => userEvent.click(screen.getByText(name, { selector: 'a, button' }));
const back = () => screen.getByRole('link', { name: /^Back to/ });

describe('the way back (ia.md section 5)', () => {
  // Verifies: FR-APP-002
  it('names the parent, and the room only for somebody who came from it', async () => {
    open('/rooms/kitchenette');
    await press('speaker');
    expect(back()).toHaveAttribute('href', '/speakers');
    expect(back()).toHaveAccessibleName('Back to Speakers');
    await press('plan');
    await press('speaker');
    expect(back()).toHaveAttribute('href', '/rooms/kitchen');
    expect(back()).toHaveAccessibleName('Back to Kitchen');
  });

  // Verifies: FR-APP-002
  it('remembers the room over a page below and over the history of the browser', async () => {
    open('/rooms/kitchen');
    await press('speaker');
    await press('logs');
    await press('speaker');
    expect(back()).toHaveTextContent('Kitchen');
    await press('other room');
    await press('history back');
    expect(screen.getByText(SPEAKER)).toBeInTheDocument();
    expect(back()).toHaveTextContent('Kitchen');
  });
});

function Search() {
  const [query, setQuery] = useKeptQuery();
  return <input aria-label="Search" value={query} onChange={(event) => setQuery(event.target.value)} />;
}

function Searched() {
  const { pathname } = useLocation();
  return pathname === '/rooms' ? <Search /> : <p>{pathname}</p>;
}

describe('the search of a page (ADR 0172)', () => {
  // Verifies: FR-APP-002
  it('is there again on the way back and up, and empty on a new visit', async () => {
    render(<TestRouter initialEntries={['/rooms']}><VisitProvider><Searched /></VisitProvider></TestRouter>);
    await userEvent.type(screen.getByRole('textbox'), 'kit');
    await act(() => testRouter().navigate('/rooms/kitchen'));
    await act(() => testRouter().navigate(-1));
    expect(screen.getByRole('textbox')).toHaveValue('kit');
    await act(() => testRouter().navigate('/rooms/kitchen'));
    await act(() => testRouter().navigate('/rooms', AS_LEFT));
    expect(screen.getByRole('textbox')).toHaveValue('kit');
    await act(() => testRouter().navigate('/speakers'));
    await act(() => testRouter().navigate('/rooms'));
    expect(screen.getByRole('textbox')).toHaveValue('');
  });
});
