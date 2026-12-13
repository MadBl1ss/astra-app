import { FRAGMENT_HEADER } from './shaders';

// Coordinates are in radii of the black hole's shadow. Sample the disc
// directly at the bent ray's intersection, without marching through empty sky.
export const HORIZON_FRAGMENT_SRC = FRAGMENT_HEADER + `
uniform vec2 uView;

float noise2(vec2 p) {
  vec2 i = floor(p), f = fract(p);
  f = f * f * (3.0 - 2.0 * f);
  return mix(mix(hash12(i), hash12(i + vec2(1, 0)), f.x),
             mix(hash12(i + vec2(0, 1)), hash12(i + 1.0), f.x), f.y);
}

float bell(float x) { return exp2(-x * x); }

// Stretch the turbulence along circular orbits. Each layer has its own
// angular speed, with the brightest filaments on the faster inner orbits.
float plasma(vec2 orbit, float r, float t, float pixel) {
  vec2 inner = rot2(t * 2.2 + r * 2.1) * orbit;
  vec2 outer = rot2(t * 1.3 + r * 1.4) * orbit;
  float eddy = noise2(outer * 3.5 + r * 2.0);
  float band = r + 0.045 * eddy + 0.018 * noise2(inner * 7.0 + r * 3.0);
  float gas = noise2(vec2(outer.x * 6.0, band * 12.0 + outer.y));
  float thread = noise2(vec2(inner.y * 11.0, band * 43.0 + inner.x * 1.5));
  float fine = noise2(vec2(outer.x * 23.0, band * 100.0 - outer.y));
  thread = mix(thread, 0.5, smoothstep(0.012, 0.06, pixel));
  fine = mix(fine, 0.5, smoothstep(0.006, 0.024, pixel));
  float density = 0.40 * eddy + 0.48 * gas + 0.55 * thread + 0.32 * fine;
  return 0.12 + density * density * density;
}

// A thin field of grains turns behind the disc. Shearing the coordinates
// curves each grain along its orbit near the photon ring.
float dust(vec2 p, float px) {
  vec2 cell = floor(p);
  float seed = hash12(cell);
  vec2 d = fract(p) - 0.2 - vec2(hash12(cell + 17.6), hash12(cell + 24.9)) * 0.6;
  float size = clamp(px, 0.07, 0.17);
  float spot = exp2(-dot(d, d) / (size * size));
  return spot * seed * seed * seed * seed;
}

void main() {
  vec2 uv = (gl_FragCoord.xy - 0.5 * uRes) / uRes.x;
  float fade = 1.0 - smoothstep(0.70, 1.0, length(uv * vec2(2.0, 2.67)));
  if (fade <= 0.0) {
    fragColor = vec4(0.0);
    return;
  }
  float t = uTime;
  float live = uLoad * uMood.x;
  float power = 0.88 + 0.16 * uMood.x + 0.16 * live - 0.18 * (uMood.z + uMood.w);
  vec2 p = rot2(0.284 + 0.022 * sin(t * 0.47) + uView.x * 0.12) * uv * 6.0;
  float px = 6.0 / uRes.x;
  float b = max(length(p), 0.0001);
  vec2 dir = p / b;
  float edge = b - 1.0;
  float outside = smoothstep(-px, px, edge);
  float grain = hash12(gl_FragCoord.xy) - 0.5;

  // First-order light bending. At the front of the tilted plane the
  // ray reaches the gas before the shadow. The far side curves overhead.
  float tilt = 0.142 + 0.015 * sin(t * 0.65) + 0.014 * live + uView.y * 0.06;
  vec2 ray = normalize(vec2(tilt, -dir.y));
  float bend = 0.13 * (1.0 - ray.y) * (1.0 - ray.y);
  float r = b * b / (length(vec2(b * ray.x, bend)) + bend);
  vec2 orbit = vec2(dir.x * ray.x, ray.y);
  float front = smoothstep(-0.2, 0.05, ray.y);
  float side = 0.5 - 0.5 * p.x / max(1.0, b);
  float boost = 0.64 + 0.89 * side;
  float pixel = fwidth(r);
  float gas = 0.0;
  if (r > 1.10 && r < 3.85) {
    float falloff = exp(-1.5 * abs(r - 1.36)) * (1.0 - smoothstep(2.6, 3.85, r));
    float heat = 0.94 * falloff + 1.15 * bell((r - 1.30) * 13.0) + 0.45 * bell((r - 1.61) * 21.0);
    gas = smoothstep(1.10, 1.33, r) * heat * plasma(orbit, r, t, pixel);
    gas *= boost * mix(1.0, 2.25, front) * power;
  }

  // A compressed second image below the shadow, and a narrow photon ring.
  float under = max(-dir.y, 0.0);
  float arc = edge - 0.095 * under;
  float streak = noise2(vec2(dir.x * 8.0 + t, arc * 96.0));
  gas += under * boost * (0.25 + 1.65 * streak) * bell(arc / (0.048 + px)) * outside;
  float width = max(px * 0.82, 0.010);
  float ring = 2.6 * bell(edge / width) + 0.65 * exp(-abs(edge) * 26.0);
  ring *= power * (0.98 + 0.46 * dir.x + 0.25 * sin(dir.y * 7.0 + t));
  ring *= 1.0 + uMood.y * sin(uRealTime * 2.5) * 0.35;

  // Diffuse spill around the disc and the two bright tangencies.
  float haze = (0.34 * bell((b - 1.16) * 4.7) + 0.065 * bell((b - 1.35) * 2.1)) * outside;
  haze += 0.50 * bell((p.y + 0.24) * 6.2) * bell(p.x * 0.38);
  haze += (0.19 * bell(p.y * 2.6) + 0.42 * bell(p.y * 12.0)) * bell((abs(p.x) - 1.67) * 1.27) * outside;
  haze *= mix(1.0, boost, outside) * power * (0.63 + 0.74 * noise2(p * 5.0 + b * 3.0));
  float spark = max(0.0, 0.48 - abs(p.y + 0.06)) * outside;
  gas += spark * (1.55 * bell((p.y + 0.082) * 50.0) + 1.2 * bell((p.y + 0.09) * 12.0)) * boost;

  // Scatter light in wisps and small, orbiting knots around the disc.
  float dustLight = 0.0;
  if (b > 1.0) {
    vec2 q = rot2(t * 0.24 - 1.21 * log(b)) * p;
    float field = noise2(q * 3.5) * 0.7 + noise2(q * 14.0) * 0.3;
    float clouds = field * field * field;
    float belt = bell(p.y * 1.2) + 0.65 * bell((b - 1.62) * 2.8);
    dustLight = dust(q * 8.0, px * 5.2) + 0.57 * dust(q * 21.0, px * 11.0);
    dustLight *= (0.08 + 2.5 * clouds + belt * 0.38) * power * smoothstep(1.0, 1.08, b);
    haze += clouds * (0.70 * belt + 0.07);
  }
  vec2 hot = p + vec2(1.34, 0.075);
  float flash = (0.78 + 0.22 * sin(3.0 * t)) * power;
  gas += flash * (1.55 * bell(length(hot) * 8.0) + 1.15 * bell(hot.x * 2.7) * bell(hot.y * 56.0));
  haze += flash * 0.7 * bell(length(hot) * 2.7);

  vec3 tint = mix(uColB, uColA, smoothstep(0.06, 0.95, side + 0.16 * p.y));
  vec3 hue = tint / max(max(tint.r, tint.b), tint.g);
  hue *= mix(hue, vec3(1.0), 0.56);
  vec3 emission = hue * hue * (gas + ring) + mix(uColB * uColB, hue * hue, 0.50) * 0.81 * haze;
  emission += (0.155 * gas * gas + 0.16 * ring * ring);
  emission += mix(hue, vec3(1.0), 0.52) * dustLight * 1.5;
  vec3 rgb = 1.0 - exp(-emission * (1.0 + 0.13 * grain));
  float alpha = max(1.0 - outside, max(rgb.r, max(rgb.g, rgb.b)));
  if (uLight > 0.5) {
    float energy = (gas + ring + haze) * (1.0 + 0.13 * grain);
    float ink = 1.0 - exp(-energy * 1.42 - 0.62 * dustLight);
    vec3 core = mix(uBed * 0.04, hue * 0.19, b * b);
    vec3 day = mix(tint * 0.62, hue * 0.86, smoothstep(0.0, 1.5, energy));
    day = mix(day, vec3(1.0), smoothstep(1.22, 5.2, energy));
    alpha = mix(1.0, ink, outside);
    rgb = mix(mix(core, day, ink), day * ink, outside);
  }
  fragColor = vec4(rgb, alpha) * fade;
}
`;
