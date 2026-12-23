import { McpManager } from '@/agent/McpDialog'
import { SectionTitle } from './SettingsDialog'

/** Settings → Connectors: MCP servers (Jira, GitHub, Obsidian…) with status, test and catalog. */
export function ConnectorsSection({ projectRoot }: { projectRoot?: string }) {
  return (
    <div className="flex h-full min-h-0 flex-col">
      <SectionTitle sub="Connectors are MCP servers the agent can use. Add them from the catalog or by hand, check their status and test the connection. Same list as /mcp in the agent input.">
        Connectors
      </SectionTitle>
      {projectRoot ? (
        <div className="-mx-5 flex min-h-0 flex-1 flex-col">
          <McpManager root={projectRoot} />
        </div>
      ) : (
        <div className="text-[13px] text-muted-foreground">Open a project: project and local connectors depend on it.</div>
      )}
    </div>
  )
}
