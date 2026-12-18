import type { ReactNode } from "react";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { cn } from "@/lib/cn";

export type DataCol<T> = [ReactNode, (row: T) => ReactNode, (string | ((row: T) => string))?, string?];

/** Shared card shell for stats panels with optional subtitle, header actions, and empty state. */
export function StatsCard(p: {
  title: ReactNode; subtitle?: ReactNode; headerExtra?: ReactNode; headerClassName?: string; titleClassName?: string;
  className?: string; contentClassName?: string; rawBody?: boolean; empty?: ReactNode; emptyClassName?: string; children: ReactNode;
}) {
  return (
    <Card className={cn("flex min-w-0 flex-col", p.className)}>
      <CardHeader className={p.headerClassName}>
        <CardTitle className={p.titleClassName}>{p.title}</CardTitle>
        {p.subtitle && <span className="hidden text-mini text-ink-3 desk:inline">{p.subtitle}</span>}
        {p.headerExtra}
      </CardHeader>
      {p.empty ? <CardContent className={p.emptyClassName}>{p.empty}</CardContent> : p.rawBody ? p.children : <CardContent className={p.contentClassName}>{p.children}</CardContent>}
    </Card>
  );
}

/** Declarative table primitive used by the token chart table view and drilldown modal. */
export function DataTable<T>({ rows, rowKey, columns, bordered, onRowClick }: {
  rows: T[]; rowKey: (row: T) => string; columns: DataCol<T>[]; bordered?: boolean; onRowClick?: (row: T) => void;
}) {
  const table = (
    <Table>
      <TableHeader><TableRow>{columns.map(([h, , , cls], i) => <TableHead key={i} className={cls}>{h}</TableHead>)}</TableRow></TableHeader>
      <TableBody>
        {rows.map((row) => (
          <TableRow key={rowKey(row)} className={onRowClick ? "cursor-pointer" : undefined} tabIndex={onRowClick ? 0 : undefined} onClick={onRowClick ? () => onRowClick(row) : undefined} onKeyDown={onRowClick ? (e) => e.key === "Enter" && onRowClick(row) : undefined}>
            {columns.map(([, render, cls], i) => <TableCell key={i} className={typeof cls === "function" ? cls(row) : cls}>{render(row)}</TableCell>)}
          </TableRow>
        ))}
      </TableBody>
    </Table>
  );
  return bordered ? <div className="overflow-hidden rounded-lg border border-line">{table}</div> : table;
}
