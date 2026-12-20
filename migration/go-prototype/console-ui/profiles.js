// Presentation preferences only. Security and financial controls are mandatory.
export const profiles={
 Lightweight:{density:'compact',charts:false},
 Standard:{density:'compact',charts:true},
 Advanced:{density:'comfortable',charts:true}
};
export function validProfile(name){return Object.hasOwn(profiles,name)||name==='Custom'}
