// Minimal raw-WebGL renderer: one fullscreen procedural background pass
// (rings + spokes + sonar sweep + pulsing core) and ONE batched gl.POINTS
// draw call for all glowing sprites (host nodes + comet heads + trails),
// with additive blending.

const BG_VS = `
attribute vec2 a_pos;
void main() { gl_Position = vec4(a_pos, 0.0, 1.0); }
`;

const BG_FS = `
precision mediump float;
uniform vec2  u_res;    // device px
uniform float u_scale;  // device px per world unit (world radius 1.0 = outer ring zone)
uniform float u_time;
uniform float u_sweep;  // sweep angle, radians
uniform float u_pulse;  // core intensity 0..~1.5

void main() {
  vec2 p = (gl_FragCoord.xy - u_res * 0.5) / u_scale;
  float r = length(p);
  float ang = atan(p.y, p.x);

  // deep-space base with a slight center lift
  vec3 col = vec3(0.008, 0.011, 0.020);
  col += vec3(0.010, 0.016, 0.030) * exp(-r * r * 0.9);

  // main orbit rings
  float rings = 0.0;
  rings += exp(-abs(r - 0.34) * 110.0);
  rings += exp(-abs(r - 0.60) * 110.0);
  rings += exp(-abs(r - 0.76) * 110.0);
  rings += exp(-abs(r - 0.92) * 110.0);
  // fine grid rings
  float fr = abs(fract(r * 10.0 + 0.5) - 0.5);
  rings += 0.22 * exp(-fr * 34.0) * smoothstep(1.06, 1.0, r);
  col += vec3(0.10, 0.22, 0.30) * rings * 0.38;

  // faint radial spokes
  float sp = abs(fract(ang / 6.2831853 * 24.0 + 0.5) - 0.5);
  col += vec3(0.08, 0.17, 0.23) * exp(-sp * 44.0) * 0.09
       * smoothstep(0.08, 0.4, r) * smoothstep(1.02, 0.96, r);

  // rotating sonar sweep (trailing luminous wedge + bright leading edge)
  float d = mod(u_sweep - ang, 6.2831853);
  float mask = smoothstep(1.02, 0.97, r) * smoothstep(0.03, 0.14, r);
  col += vec3(0.06, 0.28, 0.33) * exp(-d * 2.6) * 0.55 * mask;
  col += vec3(0.20, 0.85, 0.95) * exp(-d * 42.0) * 0.22 * mask;

  // breathing core
  float pu = u_pulse;
  col += vec3(0.90, 1.00, 1.00) * pu * exp(-r * r * 1500.0) * 1.8;
  col += vec3(0.12, 0.60, 0.70) * pu * exp(-r * r * 220.0) * 1.6;
  col += vec3(0.05, 0.28, 0.38) * pu * exp(-r * r * 34.0) * 0.7;

  gl_FragColor = vec4(col, 1.0);
}
`;

const PT_VS = `
attribute vec2  a_pos;    // world coords
attribute float a_size;   // css px
attribute vec4  a_color;  // rgb + intensity
uniform vec2  u_res;      // device px
uniform float u_scale;    // device px per world unit
uniform float u_dpr;
varying vec4 v_color;
void main() {
  vec2 clip = a_pos * u_scale / (u_res * 0.5);
  gl_Position = vec4(clip, 0.0, 1.0);
  gl_PointSize = a_size * u_dpr;
  v_color = a_color;
}
`;

const PT_FS = `
precision mediump float;
varying vec4 v_color;
void main() {
  vec2 q = gl_PointCoord * 2.0 - 1.0;
  float d2 = dot(q, q);
  if (d2 > 1.0) discard;
  // tight hot core + soft halo, additive
  float v = exp(-d2 * 5.5) + 0.32 * exp(-d2 * 1.6);
  gl_FragColor = vec4(v_color.rgb * (v * v_color.a), 1.0);
}
`;

function compile(gl, type, src) {
  const sh = gl.createShader(type);
  gl.shaderSource(sh, src);
  gl.compileShader(sh);
  if (!gl.getShaderParameter(sh, gl.COMPILE_STATUS)) {
    throw new Error('Shader compile failed: ' + gl.getShaderInfoLog(sh));
  }
  return sh;
}

function link(gl, vsSrc, fsSrc, attribs) {
  const prog = gl.createProgram();
  gl.attachShader(prog, compile(gl, gl.VERTEX_SHADER, vsSrc));
  gl.attachShader(prog, compile(gl, gl.FRAGMENT_SHADER, fsSrc));
  for (let i = 0; i < attribs.length; i++) gl.bindAttribLocation(prog, i, attribs[i]);
  gl.linkProgram(prog);
  if (!gl.getProgramParameter(prog, gl.LINK_STATUS)) {
    throw new Error('Program link failed: ' + gl.getProgramInfoLog(prog));
  }
  return prog;
}

export const FLOATS_PER_POINT = 7; // x, y, size, r, g, b, a

export class Renderer {
  constructor(canvas, maxPoints) {
    const gl = canvas.getContext('webgl', {
      alpha: false, antialias: false, depth: false, stencil: false,
      premultipliedAlpha: true, powerPreference: 'high-performance',
    });
    if (!gl) throw new Error('WebGL unavailable');
    this.gl = gl;
    this.canvas = canvas;
    this.maxPoints = maxPoints;

    // background program
    this.bgProg = link(gl, BG_VS, BG_FS, ['a_pos']);
    this.bgU = {
      res:   gl.getUniformLocation(this.bgProg, 'u_res'),
      scale: gl.getUniformLocation(this.bgProg, 'u_scale'),
      time:  gl.getUniformLocation(this.bgProg, 'u_time'),
      sweep: gl.getUniformLocation(this.bgProg, 'u_sweep'),
      pulse: gl.getUniformLocation(this.bgProg, 'u_pulse'),
    };
    this.quadBuf = gl.createBuffer();
    gl.bindBuffer(gl.ARRAY_BUFFER, this.quadBuf);
    gl.bufferData(gl.ARRAY_BUFFER,
      new Float32Array([-1, -1, 1, -1, -1, 1, -1, 1, 1, -1, 1, 1]), gl.STATIC_DRAW);

    // points program
    this.ptProg = link(gl, PT_VS, PT_FS, ['a_pos', 'a_size', 'a_color']);
    this.ptU = {
      res:   gl.getUniformLocation(this.ptProg, 'u_res'),
      scale: gl.getUniformLocation(this.ptProg, 'u_scale'),
      dpr:   gl.getUniformLocation(this.ptProg, 'u_dpr'),
    };
    this.ptBuf = gl.createBuffer();
    gl.bindBuffer(gl.ARRAY_BUFFER, this.ptBuf);
    gl.bufferData(gl.ARRAY_BUFFER, maxPoints * FLOATS_PER_POINT * 4, gl.DYNAMIC_DRAW);

    const range = gl.getParameter(gl.ALIASED_POINT_SIZE_RANGE);
    this.maxPointSizeDev = range ? range[1] : 64;

    this.dpr = 1;
    this.cssW = 1; this.cssH = 1;
    this.cssScale = 1;   // css px per world unit (for JS-side picking)
    this.devScale = 1;   // device px per world unit
    this.resize();
  }

  resize() {
    const dpr = Math.min(window.devicePixelRatio || 1, 2);
    const w = window.innerWidth, h = window.innerHeight;
    this.dpr = dpr;
    this.cssW = w; this.cssH = h;
    this.canvas.width = Math.max(1, Math.round(w * dpr));
    this.canvas.height = Math.max(1, Math.round(h * dpr));
    this.canvas.style.width = w + 'px';
    this.canvas.style.height = h + 'px';
    this.cssScale = Math.min(w, h) * 0.455;
    this.devScale = this.cssScale * dpr;
    this.maxPointSizeCss = this.maxPointSizeDev / dpr;
    this.gl.viewport(0, 0, this.canvas.width, this.canvas.height);
  }

  // verts: Float32Array of interleaved points; count: number of points
  render(time, sweep, pulse, verts, count) {
    const gl = this.gl;
    const W = this.canvas.width, H = this.canvas.height;

    // background pass (opaque, no blending)
    gl.disable(gl.BLEND);
    gl.useProgram(this.bgProg);
    gl.uniform2f(this.bgU.res, W, H);
    gl.uniform1f(this.bgU.scale, this.devScale);
    gl.uniform1f(this.bgU.time, time);
    gl.uniform1f(this.bgU.sweep, sweep);
    gl.uniform1f(this.bgU.pulse, pulse);
    gl.bindBuffer(gl.ARRAY_BUFFER, this.quadBuf);
    gl.enableVertexAttribArray(0);
    gl.vertexAttribPointer(0, 2, gl.FLOAT, false, 0, 0);
    gl.disableVertexAttribArray(1);
    gl.disableVertexAttribArray(2);
    gl.drawArrays(gl.TRIANGLES, 0, 6);

    // sprite pass — single batched draw call, additive blend
    if (count > 0) {
      if (count > this.maxPoints) count = this.maxPoints;
      gl.enable(gl.BLEND);
      gl.blendFunc(gl.ONE, gl.ONE);
      gl.useProgram(this.ptProg);
      gl.uniform2f(this.ptU.res, W, H);
      gl.uniform1f(this.ptU.scale, this.devScale);
      gl.uniform1f(this.ptU.dpr, this.dpr);
      gl.bindBuffer(gl.ARRAY_BUFFER, this.ptBuf);
      gl.bufferSubData(gl.ARRAY_BUFFER, 0, verts.subarray(0, count * FLOATS_PER_POINT));
      const stride = FLOATS_PER_POINT * 4;
      gl.enableVertexAttribArray(0);
      gl.vertexAttribPointer(0, 2, gl.FLOAT, false, stride, 0);
      gl.enableVertexAttribArray(1);
      gl.vertexAttribPointer(1, 1, gl.FLOAT, false, stride, 8);
      gl.enableVertexAttribArray(2);
      gl.vertexAttribPointer(2, 4, gl.FLOAT, false, stride, 12);
      gl.drawArrays(gl.POINTS, 0, count);
    }
  }
}
