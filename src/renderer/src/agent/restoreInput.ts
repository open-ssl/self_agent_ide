/** After a failed send: bring the text back unless the user has typed something new meanwhile. */
export const restoreText = (cur: string, sent: string): string => (cur ? cur : sent)
export const restoreList = <T,>(cur: T[], sent: T[]): T[] => (cur.length ? cur : sent)
