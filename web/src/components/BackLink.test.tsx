import { cleanup, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it } from 'vitest';
import { Link as RouterLink, useLocation, useNavigate } from 'react-router';
import { TestRouter } from '../test/router';
import { BackLink, VisitProvider, useCameFrom } from './BackLink';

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
