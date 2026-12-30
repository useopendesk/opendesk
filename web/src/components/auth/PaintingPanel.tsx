// The picture beside the sign-in forms: a painted meadow under big clouds that moves a
// little, the way it would on a warm day. The clouds billow, gusts cross the grass and
// their shadows pass over it. Wide screens only; a still picture under reduced motion,
// while the tab is hidden and where WebGL is missing.

import { useEffect, useRef, type ReactNode } from "react";
import { cn } from "@/lib/cn";

/** The focus is in the picture itself: the sky is soft behind what lies on it, the flowers in front are sharp. */
export const MEADOW = "/backdrops/meadow.webp";
const WIDE = "(min-width: 900px)";
/** Which part of the picture a narrow panel keeps, left to right: the tall cloud and the flowers. */
const FOCUS = 0.72;
/** 30 frames a second is plenty at this speed. */
const FRAME_MS = 32;

const VERTEX = "attribute vec2 p;varying vec2 v;void main(){v=vec2(p.x*.5+.5,.5-p.y*.5);gl_Position=vec4(p,0.,1.);}";
const FRAGMENT = `precision highp float;
varying vec2 v;uniform sampler2D tex;uniform float t,a,pa,ia,fx;
float hash(vec2 q){return fract(sin(dot(q,vec2(127.1,311.7)))*43758.5453);}
float noise(vec2 q){vec2 i=floor(q),f=fract(q);f=f*f*(3.-2.*f);
 return mix(mix(hash(i),hash(i+vec2(1.,0.)),f.x),mix(hash(i+vec2(0.,1.)),hash(i+vec2(1.,1.)),f.x),f.y);}
void main(){
 vec2 q=v;
 q=(q-.5)*.95+.5;
 if(pa<ia)q.x=fx+(q.x-fx)*pa/ia; else q.y=(q.y-.5)*ia/pa+.5;
 // The clouds end above the hills, and the grass starts below them: the hills stay put.
 float sky=(1.-smoothstep(.56,.68,q.y))*smoothstep(0.,.12,q.y);
 float land=smoothstep(.775,1.,q.y);
 vec2 s=q*vec2(3.4,5.);
 float n1=noise(s+vec2(t*.050,t*.030)),n2=noise(s*2.1-vec2(t*.042,-t*.055));
 vec2 d=vec2((n1-.5)*.026+(n2-.5)*.011,(n2-.5)*.015+(n1-.5)*.009)*sky;
 d.x+=sin(t*.07)*.010*sky;
 // A gust is a soft front that travels over the grass; blades nearer to you lean further.
 float gust=noise(vec2(q.x*3.2-t*.34,q.y*2.4+t*.05));
 float lean=(gust-.35)*.020+sin(q.x*46.+q.y*24.-t*1.7)*.0016;
 d.x+=lean*land;d.y+=(gust-.5)*.004*land;
 vec3 c=texture2D(tex,q+d*a).rgb;
 float shade=noise(vec2(q.x*1.7-t*.045,q.y*2.1+3.));
 c*=1.-a*.20*smoothstep(.50,.82,shade)*smoothstep(.72,.80,q.y);
 c+=a*vec3(.060,.055,.020)*smoothstep(.55,.95,gust)*land;
 c+=a*vec3(.030,.028,.018)*(n1-.5)*sky;
 c+=(hash(gl_FragCoord.xy)-.5)/170.;
 gl_FragColor=vec4(c,1.);}`;

function compile(gl: WebGLRenderingContext): WebGLProgram | null {
  const program = gl.createProgram();
  for (const [kind, source] of [[gl.VERTEX_SHADER, VERTEX], [gl.FRAGMENT_SHADER, FRAGMENT]] as const) {
    const shader = gl.createShader(kind);
    if (!shader) return null;
    gl.shaderSource(shader, source);
    gl.compileShader(shader);
    gl.attachShader(program, shader);
  }
  gl.linkProgram(program);
  return gl.getProgramParameter(program, gl.LINK_STATUS) ? program : null;
}

/** Moves the painting on a canvas over it. Returns its cleanup; the still picture stays where it can't run. */
function paint(canvas: HTMLCanvasElement): () => void {
  const gl = canvas.getContext("webgl", { antialias: false, alpha: false, powerPreference: "low-power" });
  const program = gl && compile(gl);
  if (!gl || !program) return () => {};

  gl.useProgram(program);
  const buffer = gl.createBuffer();
  gl.bindBuffer(gl.ARRAY_BUFFER, buffer);
  gl.bufferData(gl.ARRAY_BUFFER, new Float32Array([-1, -1, 3, -1, -1, 3]), gl.STATIC_DRAW);
  const position = gl.getAttribLocation(program, "p");
  gl.enableVertexAttribArray(position);
  gl.vertexAttribPointer(position, 2, gl.FLOAT, false, 0, 0);
  const uniform = (name: string) => gl.getUniformLocation(program, name);
  const time = uniform("t");
  const amount = uniform("a");
  const panelRatio = uniform("pa");
  const imageRatio = uniform("ia");
  gl.uniform1f(uniform("fx"), FOCUS);
  const texture = gl.createTexture();

  let frame = 0;
  let previous = 0;
  let elapsed = 0;
  let strength = 0;
  let ready = false;

  const draw = (now: number) => {
    frame = 0;
    const { clientWidth, clientHeight } = canvas;
    if (!clientWidth || gl.isContextLost()) return;
    frame = requestAnimationFrame(draw);
    if (previous && now - previous < FRAME_MS - 2) return;
    const step = previous ? Math.min((now - previous) / 1000, 0.1) : 0;
    previous = now;
    const scale = Math.min(window.devicePixelRatio || 1, 2);
    const width = Math.round(clientWidth * scale);
    const height = Math.round(clientHeight * scale);
    if (canvas.width !== width || canvas.height !== height) {
      canvas.width = width;
      canvas.height = height;
      gl.viewport(0, 0, width, height);
    }
    // Eases in from the still picture under it.
    strength += (1 - strength) * Math.min(1, step * 0.9);
    elapsed += step;
    gl.uniform1f(panelRatio, width / height);
    gl.uniform1f(time, elapsed);
    gl.uniform1f(amount, strength);
    gl.drawArrays(gl.TRIANGLES, 0, 3);
    canvas.style.opacity = "1";
  };
  const start = () => {
    if (!ready || frame || document.hidden) return;
    previous = 0;
    frame = requestAnimationFrame(draw);
  };
  const onVisibility = () => {
    if (!document.hidden) return start();
    cancelAnimationFrame(frame);
    frame = 0;
  };

  const image = new Image();
  image.onload = () => {
    gl.bindTexture(gl.TEXTURE_2D, texture);
    gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGB, gl.RGB, gl.UNSIGNED_BYTE, image);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_S, gl.CLAMP_TO_EDGE);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_T, gl.CLAMP_TO_EDGE);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, gl.LINEAR);
    gl.uniform1f(imageRatio, image.width / image.height);
    ready = true;
    start();
  };
  image.src = MEADOW;

  document.addEventListener("visibilitychange", onVisibility);
  return () => {
    image.onload = null;
    ready = false;
    cancelAnimationFrame(frame);
    document.removeEventListener("visibilitychange", onVisibility);
    gl.deleteTexture(texture);
    gl.deleteBuffer(buffer);
    gl.deleteProgram(program);
  };
}

/** Decoration: what is put over the painting is hidden from assistive technology with it. */
export function PaintingPanel({ className, children }: { className?: string; children?: ReactNode }) {
  const ref = useRef<HTMLCanvasElement>(null);

  useEffect(() => {
    if (!window.matchMedia) return;
    const wide = window.matchMedia(WIDE);
    const reduced = window.matchMedia("(prefers-reduced-motion: reduce)");
    let stop: (() => void) | undefined;
    const sync = () => {
      stop?.();
      stop = undefined;
      const canvas = ref.current;
      if (!canvas) return;
      canvas.style.opacity = "0";
      if (wide.matches && !reduced.matches) stop = paint(canvas);
    };
    sync();
    wide.addEventListener("change", sync);
    reduced.addEventListener("change", sync);
    return () => {
      wide.removeEventListener("change", sync);
      reduced.removeEventListener("change", sync);
      stop?.();
    };
  }, []);

  return (
    <div aria-hidden className={cn("relative overflow-hidden rounded-2xl bg-[#1c4f8c]", className)}>
      <div
        className="absolute inset-0 bg-cover dark:brightness-[0.74] dark:saturate-[0.9]"
        style={{ backgroundImage: `url(${MEADOW})`, backgroundPosition: `${FOCUS * 100}% 50%` }}
      >
        <canvas ref={ref} className="block size-full opacity-0 transition-opacity duration-1000" />
      </div>
      {children}
      <span className="pointer-events-none absolute inset-0 rounded-[inherit] shadow-[inset_0_0_0_1px_rgb(0_0_0/0.08)]" />
    </div>
  );
}
