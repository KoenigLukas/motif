/**
 * The house of motif as a card for a Home Assistant dashboard (ADR 0194): one floor at a time, seen from above,
 * with what plays in each room. The integration sends the floors (house.py); what plays comes from its players.
 * One plain module without a build. Everything that motif or a song names is set as text, never as HTML.
 */

const TEXTS = {
  en: {
    floors: 'Floors',
    noFloor: 'Other rooms',
    empty: 'motif has no rooms yet.',
    outdated: 'This motif server is too old for the floor plan. Update motif first.',
    unavailable: 'motif cannot be reached.',
    playing: 'playing',
    paused: 'paused',
    music: 'Music plays',
    offline: 'not available',
    name: 'motif house',
    description: 'A floor of your house with what plays in each room',
    title: 'Title',
    floor: 'Floor to begin with',
  },
  de: {
    floors: 'Etagen',
    noFloor: 'Weitere Räume',
    empty: 'motif hat noch keine Räume.',
    outdated: 'Dieser motif-Server ist zu alt für den Grundriss. Aktualisiere zuerst motif.',
    unavailable: 'motif ist nicht erreichbar.',
    playing: 'spielt',
    paused: 'angehalten',
    music: 'Musik spielt',
    offline: 'nicht verfügbar',
    name: 'motif-Haus',
    description: 'Eine Etage deines Hauses und was in jedem Raum spielt',
    title: 'Titel',
    floor: 'Etage am Anfang',
  },
};

const textsFor = (language) => TEXTS[(language ?? 'en').split('-')[0]] ?? TEXTS.en;

const RETRY_MS = 5000;

/** What a room shows for each state of its player; every other state is silent. */
const SOUNDS = new Set(['playing', 'buffering', 'on']);

const STYLE = `
  :host { display: block; }
  ha-card { overflow: hidden; padding: 16px; container-type: inline-size; }
  h2 { margin: 0 0 12px; font: inherit; font-size: var(--ha-card-header-font-size, 1.5em); color: var(--ha-card-header-color, var(--primary-text-color)); }
  h2:empty, .floors:empty, .note:empty { display: none; }
  .floors { display: flex; flex-wrap: wrap; gap: 8px; margin-bottom: 12px; }
  .floors button {
    min-height: 36px; padding: 0 14px; border: 1px solid var(--divider-color); border-radius: 18px; background: none;
    color: var(--primary-text-color); font: inherit; cursor: pointer;
  }
  .floors button[aria-pressed='true'] { border-color: var(--primary-color); background: var(--primary-color); color: var(--text-primary-color, #fff); }
  .floors .dot { display: inline-block; width: 7px; height: 7px; margin-left: 8px; border-radius: 50%; background: currentColor; }
  .note { padding: 16px 0; color: var(--secondary-text-color); }
  .plan { position: relative; width: 100%; margin: 0 auto; }
  /* The colours of a place in motif (web/src/styles/glass.css); every hue is equally light, so its name stays readable. */
  .plan { --tile: 0.835 0.068; --hill: 0.47 0.095; --ink: 0.25 0.05; }
  .plan.dark { --tile: 0.375 0.055; --hill: 0.7 0.085; --ink: 0.97 0.015; }
  .room {
    position: absolute; box-sizing: border-box; overflow: hidden; padding: 0; container-type: size;
    border: 2px solid oklch(var(--hill) var(--hue) / 0.4); border-radius: 8px; background: oklch(var(--tile) var(--hue));
    color: oklch(var(--ink) var(--hue)); font: inherit; text-align: left; cursor: pointer;
  }
  .hills { position: absolute; inset: 0; width: 100%; height: 100%; fill: oklch(var(--hill) var(--hue)); }
  .hills path { opacity: 0.3; }
  .hills path:first-child { opacity: 0.14; }
  .covered .hills { display: none; }
  .room.sounds { border-color: var(--primary-color); box-shadow: 0 0 14px -2px var(--primary-color); }
  .room.away { opacity: 0.5; }
  button:focus-visible { outline: 3px solid var(--primary-color); outline-offset: 2px; }
  img { position: absolute; inset: 0; width: 100%; height: 100%; object-fit: cover; }
  .paused img { filter: grayscale(0.7); }
  .label { position: absolute; inset: auto 0 0; padding: 6px 8px; line-height: 1.25; }
  .covered .label { padding-top: 22px; background: linear-gradient(transparent, rgb(0 0 0 / 0.78) 55%); color: #fff; }
  .label span { display: block; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .where { font-size: 14px; font-weight: 500; }
  .what { font-size: 12px; opacity: 0.9; }
  @container (max-height: 62px) { .what { display: none !important; } .covered .label { padding-top: 6px; } }
  @container (max-width: 76px) { .label { padding-inline: 4px; } .where { font-size: 11px; } .what { display: none !important; } }
`;

function make(tag, className, text) {
  const element = document.createElement(tag);
  if (className) element.className = className;
  if (text !== undefined) element.textContent = text;
  return element;
}

/** Five notes as a soft skyline in a box of 100 x 100, as motif draws the picture of a room (PlaceHills.tsx). */
function skyline(figure) {
  const heights = figure.map((note) => 72.5 - 11 * note);
  const points = [[-6, heights[0] + 4], ...heights.map((y, index) => [10 + 20 * index, y]), [106, heights[4] + 4]];
  const curve = points.slice(1).map(([x, y], index) => {
    const [fromX, fromY] = points[index];
    const middle = (fromX + x) / 2;
    return `C${middle} ${fromY},${middle} ${y},${x} ${y}`;
  });
  return `M-6 130L${points[0].join(' ')}${curve.join('')}L106 130Z`;
}

function hills(figure) {
  const draw = (tag, attributes) => {
    const element = document.createElementNS('http://www.w3.org/2000/svg', tag);
    for (const [name, value] of Object.entries(attributes)) element.setAttribute(name, value);
    return element;
  };
  const picture = draw('svg', { class: 'hills', viewBox: '0 0 100 100', preserveAspectRatio: 'none', 'aria-hidden': 'true' });
  picture.append(
    draw('path', { d: skyline(figure.toReversed()), transform: 'translate(0 6) scale(1 .8)' }),
    draw('path', { d: skyline(figure), transform: 'translate(0 22) scale(1 .8)' }),
  );
  return picture;
}

class MotifHouseCard extends HTMLElement {
  #config = {};
  #hass;
  #floors = [];
  #problem = null;
  /** The floor on screen: its ID, null for the rooms without one, undefined until there is one. */
  #floor;
  #stop = null;
  #retry = 0;
  /** Counts the connections, so that an answer to a former one is ignored. */
  #turn = 0;
  /** The connection whose return is waited for. */
  #connection = null;
  #back = () => this.#join();
  /** The parts of each room on screen by its player. */
  #rooms = new Map();
  #dots = new Map();
  #parts;

  static getConfigForm() {
    const texts = textsFor(document.documentElement.lang);
    return {
      schema: [
        { name: 'title', selector: { text: {} } },
        { name: 'floor', selector: { text: {} } },
      ],
      computeLabel: ({ name }) => texts[name],
    };
  }

  static getStubConfig() {
    return {};
  }

  setConfig(config) {
    const isOther = config.entry_id !== this.#config.entry_id;
    this.#config = config;
    this.#floor = undefined;
    if (isOther) {
      this.#floors = [];
      this.#join();
    }
    this.#draw();
  }

  set hass(hass) {
    const before = this.#hass;
    this.#hass = hass;
    if (!before || before.connection !== hass.connection) this.#join();
    if (before?.language !== hass.language || before?.themes?.darkMode !== hass.themes?.darkMode) this.#draw();
    // Sent for every change in the home: only a room whose player changed is written again.
    else {
      const changed = this.#floors.flatMap(({ rooms }) => rooms.filter(({ entity_id: id }) => before.states[id] !== hass.states[id]));
      for (const { entity_id: id } of changed) if (this.#rooms.has(id)) this.#show(id, this.#rooms.get(id));
      if (changed.length > 0) this.#mark();
    }
  }

  connectedCallback() {
    this.#join();
  }

  disconnectedCallback() {
    this.#leave();
  }

  getCardSize() {
    return 6;
  }

  getGridOptions() {
    return { columns: 12, min_columns: 6 };
  }

  // ---- The floors -----------------------------------------------------------------------

  async #join() {
    if (!this.isConnected || !this.#hass) return;
    this.#leave();
    const turn = this.#turn;
    this.#connection = this.#hass.connection;
    this.#connection.addEventListener('ready', this.#back);
    const again = () => {
      if (turn !== this.#turn) return;
      this.#retry = setTimeout(() => this.#join(), RETRY_MS);
    };
    const message = { type: 'motif/house', ...(this.#config.entry_id ? { entry_id: this.#config.entry_id } : {}) };
    try {
      const stop = await this.#hass.connection.subscribeMessage((event) => {
        if (turn !== this.#turn) return;
        if (event.ended) {
          this.#stop = null;
          again();
          return;
        }
        this.#problem = event.problem ?? null;
        // While motif restarts, the plan of before stays; its players say that they are away.
        if (event.floors) this.#floors = event.floors;
        this.#draw();
        // After a restart, Home Assistant answers before motif is loaded: the card asks again by itself.
      }, message, { resubscribe: false });
      if (turn === this.#turn) this.#stop = stop;
      else stop();
    } catch {
      // Home Assistant is still starting, or motif is not set up.
      if (turn !== this.#turn) return;
      this.#problem = 'unavailable';
      this.#draw();
      again();
    }
  }

  #leave() {
    this.#turn += 1;
    clearTimeout(this.#retry);
    this.#connection?.removeEventListener('ready', this.#back);
    this.#connection = null;
    // The subscription may be gone with its connection.
    Promise.resolve(this.#stop?.()).catch(() => {});
    this.#stop = null;
  }

  // ---- The picture ----------------------------------------------------------------------

  #current() {
    const found = this.#floors.find(({ id }) => id === this.#floor);
    if (found || this.#floors.length === 0) return found;
    const wanted = this.#floors.find(({ name }) => name && name === this.#config.floor);
    const heard = this.#floors.filter((floor) => this.#isHeardOn(floor));
    // As the house in motif opens: where music plays, else the floor with the most rooms.
    const first = wanted ?? (heard.length ? heard : this.#floors).reduce((best, floor) => (floor.rooms.length > best.rooms.length ? floor : best));
    this.#floor = first.id;
    return first;
  }

  #isHeardOn(floor) {
    return floor.rooms.some(({ entity_id }) => SOUNDS.has(this.#hass.states[entity_id]?.state));
  }

  #draw() {
    if (!this.#hass) return;
    const { title, floors, note, plan } = (this.#parts ??= this.#build());
    const texts = textsFor(this.#hass.language);
    title.textContent = this.#config.title ?? '';
    const current = this.#current();

    const focused = this.shadowRoot.activeElement?.dataset.key;
    floors.setAttribute('aria-label', texts.floors);
    this.#dots.clear();
    const switches = this.#floors.length < 2 ? [] : this.#floors.map((floor) => {
      const button = make('button', '', floor.name ?? texts.noFloor);
      button.type = 'button';
      button.dataset.key = `floor ${floor.id}`;
      button.setAttribute('aria-pressed', String(floor === current));
      button.addEventListener('click', () => {
        this.#floor = floor.id;
        this.#draw();
      });
      this.#dots.set(floor, button);
      return button;
    });
    floors.replaceChildren(...switches);

    note.textContent = this.#floors.length === 0 ? (this.#problem ? texts[this.#problem] : this.#stop ? texts.empty : '') : this.#problem ? texts[this.#problem] : '';

    this.#rooms.clear();
    plan.classList.toggle('dark', Boolean(this.#hass.themes?.darkMode));
    if (current) {
      plan.style.aspectRatio = `${current.width} / ${current.depth}`;
      // A deep, narrow house stays on the screen.
      plan.style.maxWidth = `calc(75vh * ${current.width / current.depth})`;
    }
    plan.replaceChildren(...(current?.rooms ?? []).map((room) => this.#room(room, current)));
    this.#mark();
    if (focused) this.shadowRoot.querySelector(`[data-key="${CSS.escape(focused)}"]`)?.focus();
  }

  #build() {
    const root = this.attachShadow({ mode: 'open' });
    const card = document.createElement('ha-card');
    const parts = { title: make('h2'), floors: make('div', 'floors'), note: make('div', 'note'), plan: make('div', 'plan') };
    parts.floors.setAttribute('role', 'group');
    parts.note.setAttribute('role', 'status');
    card.append(...Object.values(parts));
    root.append(make('style', '', STYLE), card);
    return parts;
  }

  #room({ entity_id: id, name, x, y, width, depth, hue, figure }, floor) {
    const button = make('button');
    button.type = 'button';
    button.dataset.key = id;
    const percent = (value, whole) => `${(value / whole) * 100}%`;
    Object.assign(button.style, {
      left: percent(x, floor.width),
      top: percent(y, floor.depth),
      width: percent(width, floor.width),
      height: percent(depth, floor.depth),
    });
    button.style.setProperty('--hue', hue);
    button.addEventListener('click', () => {
      this.dispatchEvent(new CustomEvent('hass-more-info', { bubbles: true, composed: true, detail: { entityId: id } }));
    });
    const cover = make('img');
    cover.alt = '';
    cover.addEventListener('error', () => {
      cover.hidden = true;
      button.classList.remove('covered');
    });
    const what = make('span', 'what');
    const label = make('div', 'label');
    label.append(make('span', 'where', name), what);
    button.append(hills(figure), cover, label);
    const parts = { button, name, cover, what };
    this.#rooms.set(id, parts);
    this.#show(id, parts);
    return button;
  }

  /** Writes what the player of a room says. */
  #show(id, { button, name, cover, what }) {
    const texts = textsFor(this.#hass.language);
    const player = this.#hass.states[id];
    const state = player?.state ?? 'unavailable';
    const isAway = state === 'unavailable';
    const sounds = SOUNDS.has(state);
    const isPaused = state === 'paused';
    const { media_title: song, media_artist: artist, entity_picture: picture } = player?.attributes ?? {};
    const hasMusic = sounds || isPaused;
    // "on" is a playback of somebody else: nothing more is known.
    const heard = hasMusic ? [song, artist].filter(Boolean).join(' · ') || texts.music : '';
    what.textContent = isAway ? texts.offline : heard;
    const address = hasMusic && picture ? this.#hass.hassUrl(picture) : '';
    if (cover.getAttribute('src') !== address) {
      if (address) cover.src = address;
      else cover.removeAttribute('src');
      cover.hidden = !address;
    }
    button.className = ['room', sounds && 'sounds', isPaused && 'paused', isAway && 'away', !cover.hidden && 'covered'].filter(Boolean).join(' ');
    const status = isAway ? texts.offline : [heard, sounds && song ? texts.playing : isPaused ? texts.paused : ''].filter(Boolean).join(', ');
    button.setAttribute('aria-label', [name, status].filter(Boolean).join(': '));
  }

  /** A dot on every floor with music, also on those that are not on screen. */
  #mark() {
    for (const [floor, button] of this.#dots) {
      const isHeard = this.#isHeardOn(floor);
      const dot = button.querySelector('.dot');
      if (isHeard && !dot) button.append(make('span', 'dot'));
      else if (!isHeard) dot?.remove();
      const label = floor.name ?? textsFor(this.#hass.language).noFloor;
      button.setAttribute('aria-label', isHeard ? `${label}, ${textsFor(this.#hass.language).music}` : label);
    }
  }
}

if (!customElements.get('motif-house-card')) {
  customElements.define('motif-house-card', MotifHouseCard);
  const { name, description } = textsFor(document.documentElement.lang || navigator.language);
  (window.customCards ??= []).push({ type: 'motif-house-card', name, description, preview: true });
}
