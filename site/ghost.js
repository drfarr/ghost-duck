// Shared drawing for the ghost duck site: the floating ghost and the way
// chat messages fade and dissolve. Both follow the terminal client
// (internal/tui) so the site looks like the real thing.
(() => {
  const FRAME = 120; // ms per animation frame, as in the TUI
  const QUACK_EVERY = 24, QUACK_FOR = 10;
  const BLINK_EVERY = 40, BLINK_FOR = 2;
  const FADE_FROM = 0.5, DISSOLVE_FROM = 0.85;
  const QUACKS = ["quack!", "quack quack", "QUACK!", "quack?"];

  // ghost draws the sprite: eyes look the way it floats, the mouth opens
  // when it quacks, the hem wiggles and it blinks now and then.
  function ghost(left, frame, quacking) {
    let eyes = left ? " ◕ ◕  " : "  ◕ ◕ ";
    let mouth = left ? "  ◡   " : "   ◡  ";
    if (frame % BLINK_EVERY >= BLINK_EVERY - BLINK_FOR) eyes = eyes.replaceAll("◕", "-");
    if (quacking) mouth = mouth.replace("◡", "o");
    const hem = Math.floor(frame / 2) % 2 ? "╰╮╭╯╰╮╭╯" : "╰╯╰╯╰╯╰╯";
    return ["  ╭────╮  ", " ╭╯    ╰╮ ", " │" + eyes + "│ ", " │" + mouth + "│ ", " │      │ ", " " + hem + " "].join("\n");
  }

  const quacking = (frame) => frame % QUACK_EVERY < QUACK_FOR;

  // Floater moves the ghost (and its speech bubble) back and forth inside
  // box, pausing to quack. Call step once per frame.
  class Floater {
    constructor({ box, group, art, bubble, still = false }) {
      Object.assign(this, { box, group, art, bubble, still, x: 0, dir: 1 });
    }
    step(frame) {
      const q = quacking(frame);
      const maxX = Math.max(this.box.clientWidth - this.group.offsetWidth, 0);
      if (!q && !this.still) {
        this.x += this.dir * 6;
        if (this.x >= maxX) { this.x = maxX; this.dir = -1; }
        if (this.x <= 0) { this.x = 0; this.dir = 1; }
      }
      this.x = Math.min(this.x, maxX);
      const left = this.dir < 0;
      const bob = !this.still && !q && Math.floor(frame / 2) % 2 === 0 ? -0.6 : 0;
      this.art.textContent = ghost(left, frame, q);
      this.group.classList.toggle("left", left);
      this.group.style.transform = `translate(${this.x}px, ${bob}em)`;
      this.bubble.classList.toggle("on", q);
      this.bubble.textContent = QUACKS[Math.floor(frame / QUACK_EVERY) % QUACKS.length];
    }
  }

  function fnv(s) {
    let h = 0x811c9dc5;
    for (const ch of new TextEncoder().encode(s)) { h ^= ch; h = Math.imul(h, 0x01000193) >>> 0; }
    return h;
  }

  // dissolve blanks out a growing, stable subset of characters (p from 0
  // to 1), with a faint speck just before each one disappears.
  function dissolve(id, s, p) {
    return [...s].map((c, i) => {
      if (c === " ") return c;
      const v = (fnv(id + ":" + i) % 1000) / 1000;
      return v < p ? " " : v < p + 0.12 ? "·" : c;
    }).join("");
  }

  const clamp01 = (x) => Math.min(1, Math.max(0, x));

  // age says how far a message has faded (0 to 1) and what is left of its
  // text, at life from 0 (just sent) to 1 (gone).
  function age(id, text, life) {
    const fade = clamp01((life - FADE_FROM) / (DISSOLVE_FROM - FADE_FROM));
    const left = life > DISSOLVE_FROM ? dissolve(id, text, (life - DISSOLVE_FROM) / (1 - DISSOLVE_FROM)) : text;
    return { fade, text: left };
  }

  function lerp(a, b, t) {
    const pa = a.match(/\w\w/g).map((x) => parseInt(x, 16));
    const pb = b.match(/\w\w/g).map((x) => parseInt(x, 16));
    return "#" + pa.map((x, i) => Math.round(x + (pb[i] - x) * t).toString(16).padStart(2, "0")).join("");
  }

  window.GhostDuck = { FRAME, ghost, quacking, Floater, age, lerp };
})();
