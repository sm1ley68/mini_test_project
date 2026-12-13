import { useLayoutEffect, useRef, type ReactNode } from "react";

const motionPreference = "(prefers-reduced-motion: no-preference)";
export const settle = "cubic-bezier(.16, 1, .3, 1)";
export const motionAllowed = () => window.matchMedia(motionPreference).matches;

export function focusWithoutJump(element: HTMLElement | null, block: ScrollLogicalPosition = "nearest") {
  if (!element) return;
  element.focus({ preventScroll: true });
  const { top, bottom } = element.getBoundingClientRect();
  if (top < 24 || bottom > window.innerHeight - 24) {
    element.scrollIntoView({ block, behavior: motionAllowed() ? "smooth" : "instant" });
  }
}

export function SmoothRegion({ children, className }: { children: ReactNode; className?: string }) {
  const frame = useRef<HTMLDivElement>(null);
  const content = useRef<HTMLDivElement>(null);

  useLayoutEffect(() => {
    const outer = frame.current;
    const inner = content.current;
    if (!outer || !inner || !window.ResizeObserver || !outer.animate) return;
    const preference = window.matchMedia(motionPreference);
    let { height, width } = inner.getBoundingClientRect();
    let animation: Animation | undefined;
    const cancel = () => { animation?.cancel(); animation = undefined; };
    const disclosures = new Set<EventTarget>();
    function trackDisclosure(event: TransitionEvent) {
      if (event.pseudoElement !== "::details-content" || event.propertyName !== "block-size" || !event.target) return;
      if (event.type === "transitionrun") {
        disclosures.add(event.target);
        cancel();
      } else {
        disclosures.delete(event.target);
      }
    }
    const observer = new ResizeObserver(([entry]) => {
      const { blockSize: nextHeight, inlineSize: nextWidth } = entry.borderBoxSize[0];
      const from = animation?.playState === "running" ? outer.getBoundingClientRect().height : height;
      const resized = Math.abs(width - nextWidth) > 1;
      height = nextHeight;
      width = nextWidth;
      // Native disclosures already change their own size smoothly.
      for (const target of disclosures) {
        if (target instanceof Node && !inner.contains(target)) disclosures.delete(target);
      }
      if (resized || !preference.matches || disclosures.size) return cancel();
      if (Math.abs(from - height) < 2) return;
      cancel();
      animation = outer.animate({ height: [`${from}px`, `${height}px`], overflow: "clip" }, {
        duration: 235, easing: "cubic-bezier(.22, .61, .36, 1)",
      });
    });
    observer.observe(inner);
    inner.addEventListener("transitionrun", trackDisclosure);
    inner.addEventListener("transitionend", trackDisclosure);
    inner.addEventListener("transitioncancel", trackDisclosure);
    preference.addEventListener("change", cancel);
    return () => {
      observer.disconnect();
      inner.removeEventListener("transitionrun", trackDisclosure);
      inner.removeEventListener("transitionend", trackDisclosure);
      inner.removeEventListener("transitioncancel", trackDisclosure);
      preference.removeEventListener("change", cancel);
      cancel();
    };
  }, []);

  return <div ref={frame} className={className ? `smooth-region ${className}` : "smooth-region"}>
    <div ref={content} className="smooth-content">{children}</div>
  </div>;
}

export function UpdateIndicator({ children }: { children: ReactNode }) {
  return <div className="update-indicator" role="status"><span className="visually-hidden">{children}</span></div>;
}
