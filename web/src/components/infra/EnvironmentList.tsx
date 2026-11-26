import { useMemo, useState } from "react";

import { DeployDialog } from "@/components/apps/DeployDialog";
import { EnvironmentCard } from "@/components/console/widgets/InfraWidgets";
import type { App } from "@/lib/delivery";
import type { Cluster, Environment } from "@/lib/infra";
import { useSession } from "@/lib/session";
import { EnvironmentFormDialog } from "./EnvironmentDialogs";

/** Environment cards: shared with the Console EnvironmentWidget so a single card component powers both. */
export function EnvironmentList({
  environments,
  clusters,
  apps = [],
  onChanged,
}: {
  environments: Environment[];
  clusters: Cluster[];
  apps?: App[];
  onChanged?: () => void;
}) {
  const session = useSession();
  const canManageEnv = session.can("infra.environment.manage");
  const canDeploy = session.can("app.release.deploy") || session.can("app.config.save");
  const [editingEnv, setEditingEnv] = useState<Environment | null>(null);
  const [deployTarget, setDeployTarget] = useState<{ app: App; environment: Environment } | null>(null);
  const clusterNames = useMemo(() => new Map(clusters.map((cluster) => [cluster.id, cluster.name])), [clusters]);

  return (
    <>
      {environments.map((environment) => (
        <EnvironmentCard
          key={environment.id}
          environment={environment}
          clusters={clusters}
          apps={apps}
          canManageEnv={canManageEnv}
          canDeploy={canDeploy}
          onEdit={() => setEditingEnv(environment)}
          onDeploy={(app) => setDeployTarget({ app, environment })}
        />
      ))}

      <EnvironmentFormDialog
        open={Boolean(editingEnv)}
        environment={editingEnv}
        clusters={clusters}
        onClose={() => setEditingEnv(null)}
        onDone={() => {
          setEditingEnv(null);
          onChanged?.();
        }}
      />

      {deployTarget ? (
        <DeployDialog
          open
          app={deployTarget.app}
          environment={deployTarget.environment}
          clusterNames={clusterNames}
          onClose={() => setDeployTarget(null)}
          onCreated={() => {
            setDeployTarget(null);
            onChanged?.();
          }}
        />
      ) : null}
    </>
  );
}
