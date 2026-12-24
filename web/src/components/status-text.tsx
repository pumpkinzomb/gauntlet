import { type StatusDomain, statusMeta, type Tone, toneClasses, toneDot, toneText } from "@/lib/status";
import { cn } from "@/lib/utils";

/**
 * Status inside a dense row: a dot and a coloured word, without a frame. Critical keeps its
 * solid fill, so it is the one state that stands out of a column. Pass `tone` and `label`
 * for a state that lib/status does not know.
 */
export function StatusText({
  className,
  ...props
}: { className?: string } & ({ domain: StatusDomain; value: string } | { tone: Tone; label: string })) {
  const { tone, label } = "domain" in props ? statusMeta(props.domain, props.value) : props;
  if (tone === "rose") {
    return (
      <span
        className={cn(
          "inline-flex w-fit items-center rounded px-1.5 py-px font-medium text-xs whitespace-nowrap",
          toneClasses.rose,
          className,
        )}
      >
        {label}
      </span>
    );
  }
  return (
    <span
      className={cn(
        "inline-flex w-fit items-center gap-1.5 font-medium text-xs whitespace-nowrap",
        toneText[tone],
        className,
      )}
    >
      <span aria-hidden className={cn("size-1.5 shrink-0 rounded-full", toneDot[tone])} />
      {label}
    </span>
  );
}
