/** The three programs of the house. Shadows are worked out from the shapes, so nothing is drawn twice. */

const HEAD = `#version 300 es
precision highp float;
`;

/** Walls, plate and speakers: a soft light from above, the light of the cover on what looks into the room. */
export const SOLID_VERTEX = `${HEAD}
layout(location=0) in vec3 aPlace;
layout(location=1) in vec3 aNormal;
layout(location=2) in vec2 aLook;
uniform mat4 uView;
uniform vec4 uAt;
out vec3 vNormal;
out vec3 vLocal;
out vec2 vLook;
vec3 turned(vec3 p) {
  float s = sin(uAt.w), c = cos(uAt.w);
  return vec3(c * p.x + s * p.z, p.y, c * p.z - s * p.x);
}
void main() {
  vNormal = turned(aNormal);
  vLocal = aPlace;
  vLook = aLook;
  gl_Position = uView * vec4(turned(aPlace) + uAt.xyz, 1.0);
}`;

export const SOLID_FRAGMENT = `${HEAD}
in vec3 vNormal;
in vec3 vLocal;
in vec2 vLook;
uniform vec3 uColours[3];
uniform vec3 uSun;
uniform float uContrast;
uniform float uTall;
uniform sampler2D uCover;
uniform float uGlow;
uniform vec2 uHalf;
uniform vec4 uAway;
uniform float uAlpha;
out vec4 colour;
void main() {
  vec3 n = normalize(vNormal);
  vec3 base = vLook.x < 0.5 ? uColours[0] : vLook.x < 1.5 ? uColours[1] : uColours[2];
  float light = dot(n, uSun) * 0.5 + 0.5;
  float shade = mix(1.0 - uContrast, 1.0 + uContrast * 0.32, light);
  float foot = smoothstep(0.0, 1.0, clamp(vLocal.y / uTall, 0.0, 1.0));
  shade *= mix(1.0 - uContrast * 0.42, 1.0, foot);
  vec3 lit = base * shade;
  if (uGlow > 0.0 && vLook.y > 0.0) {
    vec3 cover = textureLod(uCover, clamp(vLocal.xz / uHalf * 0.42 + 0.5, 0.0, 1.0), 6.0).rgb;
    float fall = mix(1.0, 0.35, clamp(vLocal.y / uTall, 0.0, 1.0));
    lit = mix(lit, cover * mix(0.9, 1.12, light), vLook.y * uGlow * fall);
  }
  colour = vec4(mix(lit, uAway.rgb, uAway.a), 1.0) * uAlpha;
}`;

/** A flat rectangle on the ground: \`uAt\` is its middle, \`uReach\` half its size. */
export const FLAT_VERTEX = `${HEAD}
layout(location=0) in vec2 aCorner;
uniform mat4 uView;
uniform vec4 uAt;
uniform vec2 uReach;
out vec2 vPlace;
void main() {
  vPlace = aCorner * uReach;
  gl_Position = uView * vec4(vPlace.x + uAt.x, uAt.y, vPlace.y + uAt.z, 1.0);
}`;

const ROUNDED = `
float rounded(vec2 p, vec2 size, float r) {
  vec2 q = abs(p) - size + r;
  return min(max(q.x, q.y), 0.0) + length(max(q, 0.0)) - r;
}`;

/**
 * The floor of a room: its colour, the lines of a metre as on its plan, the cover as a rug, and the shade of the walls.
 * `uLively` is how much of its light moves.
 */
export const FLOOR_FRAGMENT = `${HEAD}
in vec2 vPlace;
uniform vec2 uHalf;
uniform float uCorner;
uniform vec3 uFloor;
uniform vec3 uLit;
uniform float uPlay;
uniform float uRug;
uniform vec4 uRugAt;
uniform float uRugCorner;
uniform sampler2D uCover;
uniform float uTime;
uniform float uLively;
uniform float uContrast;
uniform float uLines;
uniform vec2 uSunFall;
uniform vec4 uAway;
uniform float uAlpha;
out vec4 colour;
${ROUNDED}
void main() {
  float edge = rounded(vPlace, uHalf, uCorner);
  vec3 base = mix(uFloor, uLit, uPlay);
  vec2 metre = abs(fract(vPlace + uHalf + 0.5) - 0.5) / max(fwidth(vPlace), 1e-5);
  base *= 1.0 - uLines * (1.0 - min(min(metre.x, metre.y), 1.0));
  if (uPlay > 0.0) {
    vec2 drift = vec2(sin(uTime * 0.31), cos(uTime * 0.23)) * 0.09 * uLively;
    vec2 at = vPlace / uHalf;
    vec3 glow = textureLod(uCover, clamp(at * 0.4 + 0.5 + drift, 0.0, 1.0), 6.0).rgb;
    float wide = 1.0 - smoothstep(0.35, 1.35, length(at));
    base = mix(base, glow, uPlay * (0.3 + 0.32 * wide) * (1.0 + 0.1 * uLively * sin(uTime * 0.6)));
  }
  vec2 r = vec2(uRugAt.z * vPlace.x + uRugAt.w * vPlace.y, uRugAt.z * vPlace.y - uRugAt.w * vPlace.x);
  float rug = rounded(r, uRugAt.xx, uRugCorner);
  float soft = max(fwidth(rug), 1e-4);
  base *= 1.0 - uRug * uContrast * 0.5 * (1.0 - smoothstep(0.0, 0.14, rug - 0.01));
  vec3 cover = texture(uCover, r / uRugAt.x * 0.5 + 0.5).rgb;
  base = mix(base, cover, uRug * (1.0 - smoothstep(-soft, soft, rug)));
  base *= 1.0 - uContrast * 0.75 * exp(edge * 7.0);
  float fall = rounded(vPlace + uSunFall, uHalf, uCorner);
  base *= 1.0 - uContrast * 0.55 * smoothstep(-0.09, 0.09, fall);
  colour = vec4(mix(base, uAway.rgb, uAway.a), 1.0) * uAlpha;
}`;

/** A soft shadow, the ring around the chosen speaker (`uRing` is its radius), or an outline (`uLine` is half its width). */
export const SHADE_FRAGMENT = `${HEAD}
in vec2 vPlace;
uniform vec2 uHalf;
uniform float uCorner;
uniform float uSoft;
uniform float uRing;
uniform float uLine;
uniform vec4 uColour;
out vec4 colour;
${ROUNDED}
void main() {
  float a;
  if (uRing > 0.0) {
    float d = abs(length(vPlace) - uRing) - 0.015;
    a = 1.0 - smoothstep(0.0, max(fwidth(d), 1e-4) * 1.5, d);
  } else if (uLine > 0.0) {
    float d = abs(rounded(vPlace, uHalf, uCorner)) - uLine;
    a = 1.0 - smoothstep(0.0, max(fwidth(d), 1e-4) * 1.5, d);
  } else {
    a = 1.0 - smoothstep(-uSoft, uSoft, rounded(vPlace, uHalf, uCorner));
    a *= a;
  }
  a *= uColour.a;
  colour = vec4(uColour.rgb * a, a);
}`;
