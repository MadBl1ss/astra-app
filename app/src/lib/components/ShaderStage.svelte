<script lang="ts">
  import { hex, type Rgb } from '../home/colors';
  import { HORIZON_FRAGMENT_SRC } from '../home/horizon';
  import { ORB_FRAGMENT_SRC, VERTEX_SRC } from '../home/shaders';
  import type { HomeVisual } from '../prefs.svelte';
  import type { RailLook, Tone } from '../view';

  // Both shader visuals share the same palette, motion and traffic response.
  let {
    visual,
    tone,
    beam,
    rate,
    active,
    suspended = false,
    still = false,
    initialPhase = 2.1,
  }: {
    visual: Exclude<HomeVisual, 'globe'>;
    tone: Tone;
    beam: RailLook;
    /** Bytes per second through the VPN; null when not known yet. */
    rate: number | null;
    /** False while nobody looks at the window: the GPU loop stops. */
    active: boolean;
    /** True while hidden: drop the WebGL2 context and zero the drawing buffer to free VRAM. */
    suspended?: boolean;
    /** Render a preview frame without a running loop. */
    still?: boolean;
    initialPhase?: number;
  } = $props();

  interface Palette {
    a: Rgb;
    b: Rgb;
    spark: Rgb;
    bed: Rgb;
    light: number;
  }

  interface CompiledProgram {
    program: WebGLProgram;
    uRes: WebGLUniformLocation | null;
    uHover: WebGLUniformLocation | null;
    uTime: WebGLUniformLocation | null;
    uRealTime: WebGLUniformLocation | null;
    uColA: WebGLUniformLocation | null;
    uColB: WebGLUniformLocation | null;
    uSpark: WebGLUniformLocation | null;
    uBed: WebGLUniformLocation | null;
    uLight: WebGLUniformLocation | null;
    uLoad: WebGLUniformLocation | null;
    uMood: WebGLUniformLocation | null;
    uActivity: WebGLUniformLocation | null;
    uDegraded: WebGLUniformLocation | null;
  }

  let canvas: HTMLCanvasElement | undefined = $state();
  let box = $state({ w: 0, h: 0 });
  let themeRev = $state(0);
  let contextRev = $state(0);
  const motion = matchMedia('(prefers-reduced-motion: reduce)');
  let calm = $state(motion.matches);

  $effect(() => {
    const update = () => (calm = motion.matches);
    motion.addEventListener('change', update);
    const theme = new MutationObserver(() => themeRev++);
    theme.observe(document.documentElement, { attributes: true, attributeFilter: ['data-theme'] });
    return () => {
      motion.removeEventListener('change', update);
      theme.disconnect();
    };
  });

  $effect(() => {
    if (!canvas) return;
    const el = canvas;
    const sizes = new ResizeObserver(() => (box = { w: el.clientWidth, h: el.clientHeight }));
    sizes.observe(el);
    return () => sizes.disconnect();
  });

  function normalized(value: string, fallback: Rgb): Rgb {
    const [r, g, b] = hex(value, fallback);
    return [r / 255, g / 255, b / 255];
  }

  let known: { key: string; colors: Palette } | null = null;

  function palette(el: HTMLElement, state: Tone): Palette {
    const family = state === 'busy' ? 'warn' : state;
    const key = `${family}:${themeRev}`;
    if (known?.key === key) return known.colors;
    const css = getComputedStyle(el);
    const grey: Rgb = [128, 128, 128];
    const colors: Palette = {
      a: normalized(css.getPropertyValue(`--globe-${family}-a`), grey),
      b: normalized(css.getPropertyValue(`--globe-${family}-b`), grey),
      spark: normalized(css.getPropertyValue('--globe-spark'), [255, 255, 255]),
      bed: normalized(css.getPropertyValue('--sky'), [5, 7, 10]),
      light: document.documentElement.dataset.theme === 'light' ? 1 : 0,
    };
    known = { key, colors };
    return colors;
  }

  // Same logarithmic traffic response as Globe.svelte: 0 for silence, 1 for 10+ MB/s.
  function load(bytes: number | null): number {
    if (bytes === null) return 0.35;
    return Math.min(Math.log10(1 + bytes / 20_000) / 2.7, 1);
  }

  let gl: WebGL2RenderingContext | null = null;
  let ownedContext: { el: HTMLCanvasElement; gl: WebGL2RenderingContext } | null = null;
  let compiled = $state.raw<CompiledProgram | null>(null);

  function compileShader(ctx: WebGL2RenderingContext, type: number, source: string): WebGLShader | null {
    const shader = ctx.createShader(type);
    if (!shader) return null;
    ctx.shaderSource(shader, source);
    ctx.compileShader(shader);
    if (!ctx.getShaderParameter(shader, ctx.COMPILE_STATUS)) {
      console.error('[ShaderStage] shader compile failed:', ctx.getShaderInfoLog(shader));
      ctx.deleteShader(shader);
      return null;
    }
    return shader;
  }

  function createProgram(ctx: WebGL2RenderingContext, fragment: string): CompiledProgram | null {
    const vert = compileShader(ctx, ctx.VERTEX_SHADER, VERTEX_SRC);
    if (!vert) return null;
    const frag = compileShader(ctx, ctx.FRAGMENT_SHADER, fragment);
    if (!frag) {
      ctx.deleteShader(vert);
      return null;
    }
    const program = ctx.createProgram();
    if (!program) {
      ctx.deleteShader(vert);
      ctx.deleteShader(frag);
      return null;
    }
    ctx.attachShader(program, vert);
    ctx.attachShader(program, frag);
    ctx.linkProgram(program);
    ctx.deleteShader(vert);
    ctx.deleteShader(frag);
    if (!ctx.getProgramParameter(program, ctx.LINK_STATUS)) {
      console.error('[ShaderStage] program link failed:', ctx.getProgramInfoLog(program));
      ctx.deleteProgram(program);
      return null;
    }
    return {
      program,
      uRes: ctx.getUniformLocation(program, 'uRes'),
      uHover: ctx.getUniformLocation(program, 'uHover'),
      uTime: ctx.getUniformLocation(program, 'uTime'),
      uRealTime: ctx.getUniformLocation(program, 'uRealTime'),
      uColA: ctx.getUniformLocation(program, 'uColA'),
      uColB: ctx.getUniformLocation(program, 'uColB'),
      uSpark: ctx.getUniformLocation(program, 'uSpark'),
      uBed: ctx.getUniformLocation(program, 'uBed'),
      uLight: ctx.getUniformLocation(program, 'uLight'),
      uLoad: ctx.getUniformLocation(program, 'uLoad'),
      uMood: ctx.getUniformLocation(program, 'uMood'),
      uActivity: ctx.getUniformLocation(program, 'uActivity'),
      uDegraded: ctx.getUniformLocation(program, 'uDegraded'),
    };
  }

  $effect(() => {
    void contextRev;
    if (!canvas || suspended) {
      compiled = null;
      gl = null;
      return;
    }
    const el = canvas;
    gl = el.getContext('webgl2', {
      alpha: true,
      premultipliedAlpha: true,
      antialias: false,
      depth: false,
      stencil: false,
      // We skip frames between interactions and pause when hidden or in reduced-motion mode.
      preserveDrawingBuffer: true,
      powerPreference: 'low-power',
    });
    ownedContext = gl ? { el, gl } : null;
    const fragment = visual === 'horizon' ? HORIZON_FRAGMENT_SRC : ORB_FRAGMENT_SRC;
    compiled = gl ? createProgram(gl, fragment) : null;

    const onLost = (event: Event) => {
      event.preventDefault();
      compiled = null;
    };
    const onRestored = () => {
      contextRev++;
    };
    el.addEventListener('webglcontextlost', onLost);
    el.addEventListener('webglcontextrestored', onRestored);
    return () => {
      el.removeEventListener('webglcontextlost', onLost);
      el.removeEventListener('webglcontextrestored', onRestored);
      if (gl && compiled && !gl.isContextLost()) gl.deleteProgram(compiled.program);
      compiled = null;
      gl = null;
    };
  });

  // Drop the WebGL2 context only when the <canvas> element itself unmounts
  // (on suspend or component teardown). Keeping this separate from the program
  // effect ensures `webglcontextrestored` (`contextRev++`) and `visual`
  // switches on the same canvas never lose the live context.
  $effect(() => {
    const el = canvas;
    if (!el) return;
    return () => {
      if (ownedContext?.el === el) {
        if (!ownedContext.gl.isContextLost()) {
          ownedContext.gl.getExtension('WEBGL_lose_context')?.loseContext();
        }
        ownedContext = null;
      }
      el.width = 0;
      el.height = 0;
    };
  });

  // Smoothly eased visual parameters; plain variables keep the loop off Svelte reactivity.
  let last = 0;
  let phase = 0;
  let realClock = 2.1;
  let ca: Rgb | null = null;
  let cb: Rgb | null = null;
  let cSpark: Rgb | null = null;
  let cBed: Rgb | null = null;
  let smoothLoad = 0.35;
  let mood: [number, number, number, number] = [0, 0, 0, 0];
  let activity = 0;
  let degraded = 0;
  let seeded = false;

  let aimX = 0;
  let aimY = 0;
  let strength = 0;
  let hoverX = 0;
  let hoverY = 0;
  let glow = 0;
  let motionHeat = 0;

  function aim(event: PointerEvent): void {
    if (visual !== 'horizon' || !active || calm || event.pointerType === 'touch' || !box.w || !box.h) return;
    // Fade before the canvas boundary, especially in the transparent corners.
    const dx = event.offsetX - box.w / 2;
    const dy = box.h / 2 - event.offsetY;
    const radius = 2 * Math.hypot(dx / box.w, dy / box.h);
    strength = Math.min(1, Math.max(0, (0.97 - radius) / 0.29));
    if (!strength) return;
    // Both axes use the shadow radius, one sixth of the canvas width.
    aimX = (6 * dx) / box.w;
    aimY = (6 * dy) / box.w;
    if (glow < 0.01) {
      hoverX = aimX;
      hoverY = aimY;
    }
  }

  function release(): void {
    strength = 0;
  }

  const ease = (from: number, to: number, k: number) => from + (to - from) * k;

  function updateHover(dt: number): void {
    if (strength === 0 && glow === 0) return;
    // Position lag gives a bounded estimate of motion independent of event rate.
    let lag = 0;
    if (strength > 0) {
      lag = Math.hypot(aimX - hoverX, aimY - hoverY);
      const follow = 1 - Math.exp(-dt / 0.075);
      hoverX = ease(hoverX, aimX, follow);
      hoverY = ease(hoverY, aimY, follow);
    } else {
      // Released material falls back to the rim without crossing the shadow.
      const radius = Math.max(1, Math.hypot(hoverX, hoverY));
      const fall = ease(1, 1 / radius, 1 - Math.exp(-dt / 0.24));
      hoverX *= fall;
      hoverY *= fall;
    }
    motionHeat = ease(motionHeat, Math.min(1, lag * 1.8), 1 - Math.exp(-dt / 0.14));
    glow = ease(glow, strength, 1 - Math.exp(-dt / (strength > glow ? 0.1 : 0.22)));
    if (strength === 0 && glow < 0.005) glow = motionHeat = 0;
  }

  function easeRgb(cur: Rgb | null, target: Rgb, k: number): Rgb {
    if (!cur) return [target[0], target[1], target[2]];
    return [ease(cur[0], target[0], k), ease(cur[1], target[1], k), ease(cur[2], target[2], k)];
  }

  function drawFallback(el: HTMLCanvasElement, w: number, h: number, a: Rgb, b: Rgb, bed: Rgb): void {
    const ctx = el.getContext('2d');
    if (!ctx) return;
    const cx = w / 2;
    const cy = h / 2;
    const R = Math.min(w, h) * 0.39;
    const rgb = (c: Rgb, al: number) => `rgb(${(c[0] * 255) | 0} ${(c[1] * 255) | 0} ${(c[2] * 255) | 0} / ${al})`;
    ctx.clearRect(0, 0, w, h);
    ctx.fillStyle = rgb(bed, 1);
    ctx.beginPath();
    ctx.arc(cx, cy, R, 0, Math.PI * 2);
    ctx.fill();
    const grad = ctx.createLinearGradient(cx - R, cy - R, cx + R, cy + R);
    grad.addColorStop(0, rgb(a, 0.85));
    grad.addColorStop(1, rgb(b, 0.85));
    ctx.strokeStyle = grad;
    ctx.lineWidth = Math.max(2, R * 0.04);
    ctx.beginPath();
    ctx.arc(cx, cy, R, 0, Math.PI * 2);
    ctx.stroke();
  }

  function draw(now: number, snap: boolean): void {
    const el = canvas;
    if (!el || box.w === 0 || box.h === 0) return;

    // Keep fine filaments smooth on small canvases and cap the GPU work on HiDPI.
    const dpr = visual === 'horizon'
      ? Math.min(2, 880 / box.w, Math.max(window.devicePixelRatio || 1, 540 / box.w))
      : Math.min(window.devicePixelRatio || 1, 2);
    const w = Math.max(1, Math.round(box.w * dpr));
    const h = Math.max(1, Math.round(box.h * dpr));
    if (el.width !== w || el.height !== h) {
      el.width = w;
      el.height = h;
    }

    const dt = snap || last === 0 ? 0 : Math.min((now - last) / 1000, 0.1);
    last = snap ? 0 : now;

    const want = palette(el, tone);
    const kc = snap || !ca ? 1 : 1 - Math.exp(-dt / 0.45);
    const km = snap || !seeded ? 1 : 1 - Math.exp(-dt / 0.55);
    ca = easeRgb(ca, want.a, kc);
    cb = easeRgb(cb, want.b, kc);
    cSpark = easeRgb(cSpark, want.spark, kc);
    cBed = want.bed;

    const wantLoad = beam === 'flow' && !calm ? load(rate) : 0;
    smoothLoad = snap || !seeded ? wantLoad : ease(smoothLoad, wantLoad, 1 - Math.exp(-dt / 0.65));

    const wantMood: [number, number, number, number] = [
      beam === 'flow' ? 1 : 0,
      beam === 'waiting' ? 1 : 0,
      beam === 'down' ? 1 : 0,
      beam === 'closed' ? 1 : 0,
    ];
    mood = [
      ease(mood[0], wantMood[0], km),
      ease(mood[1], wantMood[1], km),
      ease(mood[2], wantMood[2], km),
      ease(mood[3], wantMood[3], km),
    ];
    activity = ease(activity, beam === 'idle' ? 0 : 1, km);
    degraded = ease(degraded, beam === 'flow' && tone === 'warn' ? 1 : 0, km);
    seeded = true;

    // Both visuals pick up speed during active traffic.
    const pace = 0.075 + 0.095 * activity + 0.11 * smoothLoad * mood[0] + 0.16 * mood[1];
    phase += dt * pace;
    realClock += dt;

    if (!gl || !compiled) {
      if (!gl && visual === 'orb') drawFallback(el, w, h, ca, cb, cBed);
      return;
    }
    if (gl.isContextLost()) return;

    const prog = compiled;

    gl.viewport(0, 0, w, h);
    gl.clearColor(0, 0, 0, 0);
    gl.clear(gl.COLOR_BUFFER_BIT);
    gl.useProgram(prog.program);

    gl.uniform2f(prog.uRes, w, h);
    if (prog.uHover) {
      updateHover(dt);
      gl.uniform4f(prog.uHover, hoverX, hoverY, glow, motionHeat);
    }
    gl.uniform1f(prog.uTime, initialPhase + phase);
    gl.uniform1f(prog.uRealTime, realClock);
    gl.uniform3f(prog.uColA, ca[0], ca[1], ca[2]);
    gl.uniform3f(prog.uColB, cb[0], cb[1], cb[2]);
    gl.uniform3f(prog.uSpark, cSpark[0], cSpark[1], cSpark[2]);
    gl.uniform3f(prog.uBed, cBed[0], cBed[1], cBed[2]);
    gl.uniform1f(prog.uLight, want.light);
    gl.uniform1f(prog.uLoad, smoothLoad);
    gl.uniform4f(prog.uMood, mood[0], mood[1], mood[2], mood[3]);
    gl.uniform1f(prog.uActivity, activity);
    gl.uniform1f(prog.uDegraded, degraded);

    gl.drawArrays(gl.TRIANGLES, 0, 3);
  }

  $effect(() => {
    void [contextRev, compiled];
    if (!canvas || suspended || !active || calm || still || (!compiled && visual === 'horizon')) return;
    // Keep draw's reactive reads out of this effect so traffic updates don't restart the loop.
    let drawn = 0;
    let frame = requestAnimationFrame(function tick(now) {
      // Return to the idle budget even if the pointer is parked over the disc.
      const moving = motionHeat > 0.04 || Math.abs(strength - glow) > 0.04;
      if (drawn === 0 || now - drawn >= (moving ? 15 : 31)) {
        drawn = now;
        draw(now, false);
      }
      frame = requestAnimationFrame(tick);
    });
    return () => {
      cancelAnimationFrame(frame);
      last = 0;
      strength = glow = motionHeat = 0;
    };
  });

  $effect(() => {
    void [compiled, box.w, box.h, tone, beam, themeRev];
    if (canvas && !suspended && active && (calm || still)) draw(performance.now(), true);
  });
</script>

<svelte:window onblur={release} />
{#if !suspended}
  <canvas
    bind:this={canvas}
    aria-hidden="true"
    onpointerenter={aim}
    onpointermove={aim}
    onpointerleave={release}
    onpointercancel={release}
  ></canvas>
{/if}
{#if !suspended && !compiled && visual === 'horizon'}
  <!-- Static silhouette for webviews without WebGL2. -->
  <svg class="shadow" viewBox="0 0 600 450" aria-hidden="true">
    <defs>
      <linearGradient id="horizon-light">
        <stop stop-color="var(--a)" />
        <stop offset="1" stop-color="var(--b)" />
      </linearGradient>
      <path
        id="horizon-disc"
        d="M-274 0 C-250 -12 -151 0 -130 -47 C-91 -145 91 -145 130 -47 C151 0 250 -12 274 0 Q0 44 -274 0Z"
      />
    </defs>
    <g transform="translate(300 225) rotate(-17)" stroke="url(#horizon-light)" fill="none">
      <circle r="100" fill="black" stroke-width="2" />
      <path d="M-103 10 A104 104 0 0 0 103 10" stroke-width="4" opacity="0.55" />
      <use href="#horizon-disc" stroke-width="14" opacity="0.32" />
      <use href="#horizon-disc" transform="scale(1.04 1.12)" stroke-width="2" opacity="0.75" />
      <use href="#horizon-disc" stroke-width="5" />
      <path d="M-274 0 Q0 62 274 0" stroke-width="3" />
      <path d="M-240 4 Q-160 13 -25 22" stroke="white" stroke-width="2" />
    </g>
  </svg>
{/if}

<style>
  canvas {
    display: block;
    width: 100%;
    height: 100%;
  }

  .shadow {
    position: absolute;
    inset: 0;
    width: 100%;
    filter: drop-shadow(0 0 5px var(--a)) drop-shadow(0 0 13px var(--b));
  }
</style>
