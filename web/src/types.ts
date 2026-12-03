export interface Channel {
  uid: string; room_id: string; name: string; alias: string; face: string
  weibo_uid?:string
  accent: string; dark_accent: string; light_accent: string; source: string
  sources: {id:string;kind:string;name:string}[] | null
}
export interface Palette {hex:string; dark:string; light:string; coverage:number}
export interface Profile extends Channel {palette: Palette[]}
export interface Root {id:string;path:string;permissions:string[]}
export interface Settings {tray_enabled:boolean;
  revision:number; roots:Root[]|null; ffmpeg_path:string; ffprobe_path:string
  default_channel:string; switcher:'dots'|'list'|'grid'; startup_view:View
  order:string; default_muted:boolean; skip_silence:boolean; auto_update:boolean; update_mirror?:string
  shortcuts:Record<string,string>
}
export type View='radio'|'live'|'epg'|'settings'|'about'|'playlist'|'wall'|'dashboard'|'recorder'|'social'|'insights'
export interface Status {
  owner:boolean; can_control:boolean; csrf:string; logged_in:boolean; account_unavailable?:boolean; insecure_lan:boolean; has_bili_csrf:boolean
  keepalive_enabled:boolean; session_expired:boolean; last_refreshed_at:string|null; last_refresh_check_at:string|null
  account_gen:number; main_cooldown_sec:number; live_cooldown_sec:number; uid?:string; name?:string; face?:string; vip?:number
}
export interface DetectedTool {path:string;source:'custom'|'managed'|'path'|'missing'}
export interface DataProfile {path:string;mode:'system'|'local'|'explicit'|'portable';reason:string;can_migrate:boolean;migration?:'done'|'failed'}
export interface Capabilities {data_profile?:DataProfile;media_tools?:{ffmpeg:DetectedTool;ffprobe:DetectedTool};tray_available?:boolean;tray_active?:boolean;ffmpeg:boolean;ffprobe:boolean;os:string;version:string;build_time:string;active_children?:number}
export interface Part {uid:string;bvid:string;page?:number;cid:string;title:string;category:string;duration_sec:number;published_at:number;activity:number}
export function programURL(part:Part):string {
  const url='https://www.bilibili.com/video/'+encodeURIComponent(part.bvid)+'/'
  return part.page && Number.isInteger(part.page) && part.page>0 ? url+'?p='+part.page : url
}
export type Program=Part&{start_at:number}
export interface Revision {revision_id:string;parts:Part[];activation_epoch:number;total_cycle_sec:number}
export interface Plan {plan_id:string;generation:number;container:string;transport:string;seek_model:string;media_handle:string;fallbacks:Plan[];degraded:boolean;quality:number}
export interface Room {room_id:string;title:string;live_status:number;area_name:string;online:number;watched?:number;popularity?:number}
export interface ChatEvent {type:string;uid?:string;name?:string;text?:string;image?:string;medal?:string;count?:number;guard?:number;timestamp?:number;id?:string;action?:number;color?:number}
export interface Emoji {pkg_id:number;pkg_name:string;emoticon_id?:number;width?:number;height?:number;emoticon_unique:string;emoji:string;url:string;perm:number}
export type MediaRef={kind:'bilibili';uid:string;bvid:string;cid:string}|{kind:'local_recording';recording_id:string;fragment_id:string;media_revision:string}
export interface Candidate {candidate_id:string;start_ms:number;end_ms:number;track:'chapter'|'overlay';kind:string;title:string;source:string;confidence:number;evidence:string[]}
export interface Annotation {revision:number;chapters:Candidate[];overlays:Candidate[];marks_ms:number[];undo_stack:unknown[]}
export interface AnalysisRun {run_id:string;missing_inputs:string[];preset_name:string;raw_observations:{silences:{start_ms:number;end_ms:number}[];freezes:{start_ms:number;end_ms:number}[];comments:number[];danmaku_bins_15s:number[]};candidates:Candidate[]}
export type LatestAnalysis={found:false;run:null}|{found:true;run:AnalysisRun}
export interface Job {stage?:string; id:string;phase:string;progress:number;error?:string;run?:AnalysisRun}
export interface Update {source?:string;verified_install?:boolean;available:boolean;releases:{version:string;body:string}[];download_url:string}
export const partId = (part:Part) => part.bvid+'_'+part.cid
export const timestamp = (sec:number) => {
  if (!Number.isFinite(sec)) return '00:00'
  const n=Math.max(0,Math.floor(sec))
  const clock=[Math.floor(n/60)%60,n%60].map(v=>String(v).padStart(2,'0')).join(':')
  return n>=3600 ? Math.floor(n/3600)+':'+clock : clock
}
