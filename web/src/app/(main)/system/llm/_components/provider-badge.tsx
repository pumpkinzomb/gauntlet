import { Badge } from "@/components/ui/badge";
import { type LLMConnection, protocolLabel, providerBrand } from "@/lib/llm-provider-brand";

/** Names the vendor behind a connection; the wire protocol is on hover. */
export function ProviderBadge({ connection }: { connection: LLMConnection }) {
  return (
    <Badge variant="outline" className="max-w-full" title={protocolLabel(connection.format)} lang="en">
      <span className="truncate">{providerBrand(connection)}</span>
    </Badge>
  );
}
