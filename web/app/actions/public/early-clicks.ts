type HeldClicks = { held: HTMLButtonElement[]; hydrated: boolean }

const holderName = '__entEarlyClicks'

export const holdEarlyClicksScript = `(()=>{let state={held:[],hydrated:false};window.${holderName}=state;document.addEventListener('click',(event)=>{if(state.hydrated)return;let button=event.target instanceof Element?event.target.closest('button[type="button"]'):null;if(!button||button.disabled)return;event.preventDefault();event.stopImmediatePropagation();state.held.push(button)},true);setTimeout(()=>{state.hydrated=true},10000)})()`

export function replayEarlyClicks() {
  let state = (window as unknown as Record<string, HeldClicks | undefined>)[holderName]
  if (!state) return
  state.hydrated = true
  let last = state.held.at(-1)
  state.held = []
  if (last?.isConnected && !last.disabled) last.click()
}
