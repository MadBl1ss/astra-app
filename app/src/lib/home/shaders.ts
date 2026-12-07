// WebGL2 GLSL ES 3.00 shader for the "Сфера" Home visual.
// Physically inspired 3D optical glass sphere: analytical front/back ray-sphere
// double refraction, total internal reflection, 6-wavelength Cauchy dispersion,
// and a smoothly breathing internal lens potential refracting multi-colored
// sculpted studio light strips inside a deep dark (or light-theme white) room.

export const VERTEX_SRC = `#version 300 es
precision highp float;

// One oversized triangle covers the viewport with zero vertex buffers.
void main() {
  vec2 pos = vec2(
    gl_VertexID == 1 ? 3.0 : -1.0,
    gl_VertexID == 2 ? 3.0 : -1.0
  );
  gl_Position = vec4(pos, 0.0, 1.0);
}
`;

export const ORB_FRAGMENT_SRC = `#version 300 es
precision highp float;

uniform vec2 uRes;
uniform float uTime;
uniform float uRealTime;
uniform vec3 uColA;
uniform vec3 uColB;
uniform vec3 uSpark;
uniform vec3 uBed;
uniform float uLight;
uniform float uLoad;
// (flow, waiting, down, closed); all zero means idle (VPN off).
uniform vec4 uMood;
uniform float uActivity;
uniform float uDegraded;

out vec4 fragColor;

const float PI = 3.14159265359;
const float TAU = 6.28318530718;

mat2 rot2(float a) {
  float c = cos(a), s = sin(a);
  return mat2(c, -s, s, c);
}

float hash12(vec2 p) {
  vec3 p3 = fract(vec3(p.xyx) * 0.1031);
  p3 += dot(p3, p3.yzx + 33.33);
  return fract((p3.x + p3.y) * p3.z);
}

// Smooth, broad 3D optical thickness potential: models a slowly breathing
// liquid-glass lens so refracted studio lights fold into organic S-curves
// and deep obsidian shadow pockets rather than rigid 2D shapes.
float lensPotential(vec3 p, float t) {
  vec3 q = p;
  q.xz = rot2(t * 0.30) * q.xz;
  q.yz = rot2(t * 0.19) * q.yz;
  float h1 = sin(q.x * 1.90 + q.y * 1.30 + t * 0.48) * cos(q.z * 1.65 - t * 0.34);
  float h2 = sin(q.y * 2.40 - q.z * 1.75 - t * 0.31) * cos(q.x * 1.50 + t * 0.27);
  float h3 = sin((q.x - q.y) * 1.40 + q.z * 1.60 + t * 0.22) * 0.42;
  return h1 * 0.65 + h2 * 0.44 + h3 * 0.34;
}

// Curl-free 3D optical normal gradient of the liquid-glass lens.
vec3 lensGrad(vec3 p, float t) {
  const float e = 0.04;
  float c = lensPotential(p, t);
  return vec3(
    lensPotential(p + vec3(e, 0.0, 0.0), t) - c,
    lensPotential(p + vec3(0.0, e, 0.0), t) - c,
    lensPotential(p + vec3(0.0, 0.0, e), t) - c
  ) / e;
}

// Subtle balanced wavelength tint across the 6 Cauchy dispersion samples:
// preserves uColA (emerald in ok) at low u and shifts cleanly toward uColB at high u.
vec3 spectralWeight(float u) {
  return mix(vec3(0.96, 1.12, 0.94), vec3(0.90, 1.00, 1.14), u);
}

// Multi-colored dark 3D studio environment surrounding the crystal sphere.
// ~68% pure obsidian darkness + 3 sculpted colored softbox light ribbons
// drifting slowly in 3D space so real Snell refraction creates rich, vivid,
// jewel-toned liquid caustics with distinct color separation and deep voids.
vec3 studioLight(vec3 dir, float t, float flow, float waiting, float down, float closed, float live) {
  vec3 d = normalize(dir);
  d.xz = rot2(t * 0.22) * d.xz;
  d.xy = rot2(-t * 0.14) * d.xy;

  // Harmonious jewel shades built strictly from Astra's state tokens.
  vec3 colA = uColA;
  vec3 colB = uColB;
  vec3 colMid = mix(colA, colB, 0.42);
  vec3 colDeep = mix(colA, colB, 0.72) * 0.85;

  // Softbox 1: primary broad sweeping uColA (emerald) -> aqua ribbon curving
  // across the studio hemisphere.
  vec3 n1 = normalize(vec3(0.56, 0.64, 0.52));
  float p1 = dot(d, n1) + 0.22 * sin(d.x * 2.6 - d.y * 2.1 + t * 0.42);
  float s1Mask = smoothstep(-0.55, 0.42, -d.x + d.y * 0.35);
  float strip1 = exp(-pow(p1 - 0.16, 2.0) * 14.5) * s1Mask;
  float strip1Core = exp(-pow(p1 - 0.16, 2.0) * 48.0) * s1Mask;
  vec3 c1 = mix(colA, colMid, smoothstep(-0.2, 0.65, d.y + 0.25 * d.x));
  vec3 light1 = c1 * (strip1 * 1.62) + mix(c1, uSpark, 0.52) * (strip1Core * 0.65);

  // Softbox 2: sleek high-contrast uColB -> uColA curved rim light on the
  // opposing hemisphere (refracts into a crisp glowing curved arc with a real
  // dark glass wall gap!).
  vec3 n2 = normalize(vec3(-0.74, 0.44, -0.50));
  float p2 = dot(d, n2) + 0.14 * cos(d.y * 2.9 + t * 0.34);
  float s2Mask = smoothstep(-0.28, 0.60, d.x - d.y * 0.25);
  float strip2 = exp(-pow(p2 - 0.40, 2.0) * 24.0) * s2Mask;
  float strip2Core = exp(-pow(p2 - 0.40, 2.0) * 72.0) * s2Mask;
  vec3 c2 = mix(colB, colA, smoothstep(-0.15, 0.65, -d.y));
  vec3 light2 = c2 * (strip2 * 1.55) + mix(c2, uSpark, 0.46) * (strip2Core * 0.58);

  // Softbox 3: delicate slender upper-back light bar that bends into an
  // organic diagonal glowing veil floating inside the obsidian void.
  vec3 n3 = normalize(vec3(-0.20, -0.82, 0.53));
  float p3 = dot(d, n3) + 0.12 * sin(d.z * 3.2 - t * 0.28);
  float strip3 = exp(-pow(p3 - 0.24, 2.0) * 22.0) * smoothstep(-0.35, 0.55, -d.z);
  vec3 c3 = mix(colA, colDeep, smoothstep(-0.45, 0.55, d.x));
  vec3 light3 = c3 * (strip3 * (1.05 + 0.35 * flow));

  // Waiting state: warm orbiting studio light sweeps gracefully around the orb.
  vec3 waitDir = normalize(vec3(cos(uRealTime * 0.88), sin(uRealTime * 0.88) * 0.72, 0.32));
  float wBand = exp(-pow(dot(d, waitDir) - 0.60, 2.0) * 16.0);
  vec3 waitLight = mix(colA, colB, 0.35) * (waiting * wBand * 1.65);

  // Server-down state softens and breaks the studio lighting unevenly.
  float downMod = mix(1.0, 0.42 + 0.58 * smoothstep(-0.2, 0.55, sin(d.x * 2.5 + d.y * 2.0 + uRealTime * 0.45)), down);

  // Kill-switch (closed): crisp equatorial crimson/magenta ring light around
  // the glass perimeter while the interior stays deep obsidian black.
  float lockBand = exp(-pow(abs(d.z) - 0.16, 2.0) * 28.0);
  vec3 lockLight = mix(colA, colB, 0.5 + 0.5 * sin(atan(d.y, d.x) * 2.0 + t)) * (closed * lockBand * 1.85);
  float lockMute = 1.0 - closed * 0.72;

  // Idle (VPN off): serene, low-key nocturnal indigo/periwinkle sheen.
  float gain = mix(0.46, 1.05 + 0.22 * uLoad, live);

  return ((light1 + light2 + light3) * lockMute + waitLight + lockLight) * downMod * gain;
}

// Color-preserving optical tone curve: keeps emerald, turquoise, and sapphire
// lush and luminous while softly compressing peaks so edges NEVER clip into
// flat chalky white walls.
vec3 toneGlass(vec3 c) {
  vec3 x = max(c, 0.0);
  float lum = dot(x, vec3(0.2126, 0.7152, 0.0722));
  float mappedLum = (lum * (1.0 + lum * 0.16)) / (1.0 + lum * 0.96);
  vec3 res = x * (mappedLum / max(lum, 1e-4));
  // Subtle creamy incandescent lift strictly on the very brightest caustic crest.
  float crest = smoothstep(0.82, 1.65, lum);
  res = mix(res, mix(res, vec3(min(mappedLum * 1.06, 0.96)), 0.55), crest * 0.70);
  return clamp(res, 0.0, 1.0);
}

void main() {
  vec2 p = (gl_FragCoord.xy - 0.5 * uRes) / (0.5 * min(uRes.x, uRes.y));
  float rad = length(p);
  float edgeFade = smoothstep(1.0, 0.80, rad);
  if (edgeFade <= 0.001) {
    fragColor = vec4(0.0);
    return;
  }

  float flow = uMood.x;
  float waiting = uMood.y;
  float down = uMood.z;
  float closed = uMood.w;
  float live = uActivity;
  float t = uTime;

  // Perspective 3D camera framing the unit crystal sphere cleanly at rad = 0.785.
  const float CAM_D = 2.86;
  const float FOCAL = 2.08;
  vec3 ro = vec3(0.0, 0.0, CAM_D);
  vec3 rd = normalize(vec3(p, -FOCAL));

  float b = dot(ro, rd);
  float c = dot(ro, ro) - 1.0;
  float disc = b * b - c;

  float silhouetteEdge = 0.026;
  float sphereMask = smoothstep(-silhouetteEdge, silhouetteEdge, disc);

  // Subtle static fine analog grain (zero temporal buzz).
  float grain = (hash12(gl_FragCoord.xy) - 0.5) * 2.0;

  // ---- Restrained asymmetrical outer chromatic halo matching the studio rig ----
  float rimR = 0.785;
  float extDist = max(rad - rimR, 0.0);
  vec3 grazingDir = normalize(vec3(p / max(rad, 1e-4), -0.32));
  vec3 extA = studioLight(normalize(grazingDir + vec3(0.16, -0.09, 0.0)), t, flow, waiting, down, closed, live);
  vec3 extB = studioLight(normalize(grazingDir - vec3(0.16, -0.09, 0.0)), t, flow, waiting, down, closed, live);
  float extFallA = exp(-extDist * 16.0);
  float extFallB = exp(-extDist * 11.0);
  vec3 extDark = extA * extFallA * 0.34 + extB * extFallB * 0.36;

  if (sphereMask <= 0.001) {
    vec3 g = clamp(toneGlass(extDark) + grain * 0.014 * clamp(length(extDark), 0.0, 1.0), 0.0, 1.0);
    float ga = clamp(max(g.r, max(g.g, g.b)) * edgeFade, 0.0, 1.0);
    vec3 darkOut = min(g * edgeFade, vec3(ga));

    vec3 lExtSum = extA * extFallA + extB * extFallB;
    float lExtMag = dot(lExtSum, vec3(0.299, 0.587, 0.114));
    vec3 lExtCol = lExtSum / max(lExtMag, 0.001);
    float lExtA = clamp(lExtMag * 0.15 * edgeFade, 0.0, 0.34);
    vec3 lightOut = clamp(lExtCol, 0.0, 1.0) * lExtA;

    vec3 rgb = mix(darkOut, lightOut, uLight);
    float a = mix(ga, lExtA, uLight);
    fragColor = vec4(min(rgb, vec3(a)), a);
    return;
  }

  float tHit = -b - sqrt(max(disc, 0.0));
  vec3 p1 = normalize(ro + rd * tHit);
  vec3 N1 = p1;

  float ndvGeo = clamp(dot(N1, -rd), 0.0, 1.0);
  float bendStrength = mix(0.25, 0.33, live) * (1.0 - 0.55 * closed) * smoothstep(0.0, 0.32, ndvGeo);
  vec3 N1opt = normalize(N1 + lensGrad(p1, t) * bendStrength);
  float ndv = clamp(dot(N1opt, -rd), 0.0, 1.0);

  // ---- 6-wavelength spectral double-refraction + total internal reflection ----
  vec3 refrAccum = vec3(0.0);
  vec3 reflAccum = vec3(0.0);
  float specSum = 0.0;

  const int SPECTRA = 6;
  for (int i = 0; i < SPECTRA; i++) {
    float u = float(i) / float(SPECTRA - 1);
    // Lush Cauchy glass dispersion spreads wavelengths cleanly along every fold.
    float ior = mix(1.15, 1.58, u);
    vec3 sw = spectralWeight(u);

    // 1. Entry Snell refraction into the crystal lens.
    vec3 rdIn = refract(rd, N1opt, 1.0 / ior);
    float chord = max(-2.0 * dot(p1, rdIn), 0.05);
    vec3 p2 = normalize(p1 + rdIn * chord);
    vec3 N2opt = normalize(p2 + lensGrad(p2, t) * (bendStrength * 0.88));

    // 2. Exit Snell refraction out to the 3D studio (with real TIR bounce at
    //    grazing internal angles -> sleek curved rim separated by dark glass!).
    vec3 rdOut = refract(rdIn, -N2opt, ior);
    float tirBoost = 1.0;
    if (dot(rdOut, rdOut) < 0.001) {
      vec3 rdBounce = reflect(rdIn, -N2opt);
      float chord2 = max(-2.0 * dot(p2, rdBounce), 0.05);
      vec3 p3 = normalize(p2 + rdBounce * chord2);
      vec3 rdOut2 = refract(rdBounce, -p3, ior);
      rdOut = dot(rdOut2, rdOut2) > 0.001 ? rdOut2 : rdBounce;
      tirBoost = 1.18;
    }

    vec3 sampleCol = studioLight(rdOut, t, flow, waiting, down, closed, live) * sw * tirBoost;

    // Gentle Beer-Lambert depth absorption keeps the center moody & dimensional.
    float depthAtten = exp(-chord * 0.16);
    // Keeps outer grazing silhouette silky and jewel-like instead of chalky white.
    float limbGuard = smoothstep(0.0, 0.16, ndvGeo) * 0.72 + 0.28;

    refrAccum += sampleCol * (depthAtten * limbGuard);

    // Subtle chromatically dispersed front-surface Fresnel reflection.
    vec3 rdRefl = reflect(rd, normalize(N1opt + vec3((u - 0.5) * 0.09, (0.5 - u) * 0.07, 0.0)));
    float fres = 0.03 + 0.65 * pow(1.0 - ndv, 4.0);
    vec3 reflCol = studioLight(rdRefl, t, flow, waiting, down, closed, live) * sw;
    reflAccum += reflCol * (fres * 0.68);
    specSum += 1.0;
  }

  vec3 glassLight = (refrAccum * 1.42 + reflAccum * 1.02) / specSum;

  // Whisper-thin asymmetric rim glass catchlight strictly on illuminated limbs.
  float rimMag = clamp(dot(extA + extB, vec3(0.299, 0.587, 0.114)) * 0.55, 0.0, 1.0);
  float glassEdge = pow(1.0 - ndvGeo, 4.8) * (0.14 + 0.24 * live) * (0.20 + 0.80 * rimMag);
  glassLight += mix(uColA, uColB, 0.50) * glassEdge;

  // Delicate static film grain strictly in luminous mid-tone gradients.
  float lumRaw = dot(glassLight, vec3(0.2126, 0.7152, 0.0722));
  float grainMask = smoothstep(0.04, 0.30, lumRaw) * smoothstep(1.55, 0.55, lumRaw);
  float fineGrain = grain * 0.038 * grainMask;

  // Deep obsidian void base (#05070a) -> true chiaroscuro drama!
  vec3 darkInterior = uBed * 0.96 + glassLight;
  darkInterior *= 1.0 - uDegraded * 0.12 * (0.5 + 0.5 * sin(uRealTime * 6.0));
  vec3 mappedDark = clamp(toneGlass(darkInterior) + fineGrain, 0.0, 1.0);

  vec3 extMapped = clamp(toneGlass(extDark), 0.0, 1.0);
  float extAlpha = clamp(max(extMapped.r, max(extMapped.g, extMapped.b)), 0.0, 1.0);
  float darkA = clamp(max(sphereMask, extAlpha) * edgeFade, 0.0, 1.0);
  vec3 darkRgb = mix(extMapped, mappedDark, sphereMask) * edgeFade;
  darkRgb = min(darkRgb, vec3(darkA));

  // ---- Light theme: sculptural refractive crystal marble on pure white ----
  vec3 lLightRaw = (refrAccum * 1.25 + reflAccum * 0.75) / specSum;
  float lMag = dot(lLightRaw, vec3(0.2126, 0.7152, 0.0722));
  float lMix = clamp(lMag * 0.88, 0.0, 0.90);
  vec3 lTint = clamp((lLightRaw / max(lMag, 0.001)) * 0.76, 0.0, 1.0);

  vec3 quartz = mix(vec3(0.955, 0.968, 0.985), mix(uColA, uColB, 0.55) * 0.80, 0.08 + 0.18 * pow(1.0 - ndvGeo, 2.3));
  // Subtle darker sapphire-slate glass depth inside unlit refractive pockets.
  float pocket = smoothstep(0.45, 0.04, lMag) * smoothstep(0.92, 0.16, rad);
  quartz = mix(quartz, mix(vec3(0.82, 0.88, 0.94), uColB * 0.52, 0.28), pocket * 0.42);

  vec3 lightInterior = mix(quartz, lTint, lMix);
  // Crisp highlight crest on white where focal caustics peak.
  float lCrest = smoothstep(0.95, 1.75, lMag);
  lightInterior = mix(lightInterior, vec3(1.0), lCrest * 0.68);
  float lRim = pow(1.0 - ndvGeo, 3.4) * (0.28 + 0.45 * rimMag);
  lightInterior = mix(lightInterior, mix(uColA, uColB, 0.45) * 0.82, clamp(lRim * 0.62, 0.0, 0.68));
  lightInterior = clamp(lightInterior + grain * 0.020 * lMix, 0.0, 1.0);

  vec3 lExtSum2 = extA * extFallA + extB * extFallB;
  float lExtMag2 = dot(lExtSum2, vec3(0.299, 0.587, 0.114));
  vec3 lExtCol2 = clamp(lExtSum2 / max(lExtMag2, 0.001), 0.0, 1.0);
  float lExtA2 = clamp(lExtMag2 * 0.14, 0.0, 0.34);
  float lightA = clamp(max(sphereMask * 0.97, lExtA2) * edgeFade, 0.0, 1.0);
  vec3 lightCol = mix(lExtCol2, lightInterior, sphereMask);
  vec3 lightRgb = clamp(lightCol, 0.0, 1.0) * lightA;

  vec3 finalRgb = mix(darkRgb, lightRgb, uLight);
  float finalA = mix(darkA, lightA, uLight);
  fragColor = vec4(min(finalRgb, vec3(finalA)), finalA);
}
`;
