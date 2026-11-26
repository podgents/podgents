import { useState, type ComponentProps } from "react";

import { EMPTY_TOPIC_FILTERS } from "@/components/topics/TopicFilterMenu";
import { TopicRail } from "@/components/topics/TopicRail";

/** Rail with the page-owned filter state, so tests interact with the same controlled props as the app. */
export function TopicRailHarness(props: Omit<ComponentProps<typeof TopicRail>, "filters" | "onFiltersChange">) {
  const [filters, setFilters] = useState(EMPTY_TOPIC_FILTERS);
  return <TopicRail {...props} filters={filters} onFiltersChange={setFilters} />;
}
