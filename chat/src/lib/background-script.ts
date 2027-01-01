// Apart from background.ts, for the layout, which the browser doesn't run.

// BACKGROUND_KEY is where the browser keeps the background picked.
export const BACKGROUND_KEY = "agentapi.background";

// BACKGROUND_SCRIPT runs before the page paints, so a picked background
// doesn't flash the default first; the theme's script does the same.
export const BACKGROUND_SCRIPT = `try{var b=localStorage.getItem(${JSON.stringify(BACKGROUND_KEY)});if(b==="crisp"||b==="paper")document.documentElement.dataset.background=b}catch(e){}`;
