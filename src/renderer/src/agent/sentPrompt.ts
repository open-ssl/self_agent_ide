/** The prompt actually sent for a user message; older/pending items may lack `sentPrompt`. */
export function sentPromptOf(item: { text?: string; sentPrompt?: string }): string {
  return item.sentPrompt ?? item.text ?? ''
}
