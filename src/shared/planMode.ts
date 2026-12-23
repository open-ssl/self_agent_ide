/** The mode a space gets after a plan is accepted: Factory stays Factory, anything else goes to Code. */
export function modeAfterPlanAccept(currentModeId: string | undefined, codeModeId: string | undefined): string | undefined {
  return currentModeId === 'factory' ? currentModeId : codeModeId
}
