import { ClusterCard } from "@/components/console/widgets/InfraWidgets";
import type { Cluster } from "@/lib/infra";

/** Cluster cards: shared with the Console ClusterWidget so a single card component powers both. */
export function ClusterList({
  clusters,
  environmentNames,
  onChanged,
}: {
  clusters: Cluster[];
  environmentNames: Map<string, string>;
  onChanged?: () => void;
}) {
  return (
    <>
      {clusters.map((cluster) => (
        <ClusterCard
          key={cluster.id}
          cluster={cluster}
          environmentNames={environmentNames}
          onChanged={onChanged}
        />
      ))}
    </>
  );
}
