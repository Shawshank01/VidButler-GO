package main

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/Shawshank01/VidButler-GO/internal/backend"
	"github.com/Shawshank01/VidButler-GO/internal/desktop"
	"github.com/Shawshank01/VidButler-GO/internal/settings"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
	"github.com/zalando/go-keyring"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	if profile := os.Getenv("VIDBUTLER_RELAUNCH_PROFILE"); profile != "" {
		build, err := loadBuildInfo()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		desktop.NewApp(backend.New(profile, ""), profile, http.NotFoundHandler(), build)
		fmt.Fprintln(os.Stderr, "the second instance did not hand off to the running app")
		os.Exit(1)
	}
	if os.Getenv("VIDBUTLER_NATIVE_SMOKE") != "1" {
		os.Exit(m.Run())
	}
	if e := nativeSmoke(); e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
	fmt.Println("native Classic and AI smoke passed")
	os.Exit(0)
}

func checkNativeRelaunch(win *application.WebviewWindow, profile string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	win.Minimise()
	for !win.IsMinimised() {
		if ctx.Err() != nil {
			return fmt.Errorf("could not minimise the window before relaunch")
		}
		time.Sleep(20 * time.Millisecond)
	}
	relaunch := exec.CommandContext(ctx, exe)
	relaunch.Env = append(os.Environ(), "VIDBUTLER_RELAUNCH_PROFILE="+profile)
	if output, err := relaunch.CombinedOutput(); err != nil {
		return fmt.Errorf("second instance: %w: %s", err, output)
	}
	for win.IsMinimised() || !win.IsFocused() {
		if ctx.Err() != nil {
			return fmt.Errorf("second instance did not restore and focus the original window")
		}
		time.Sleep(20 * time.Millisecond)
	}
	return nil
}

func nativeSmoke() error {
	scratch, e := os.MkdirTemp("", "vidbutler-window-")
	if e != nil {
		return e
	}
	defer os.RemoveAll(scratch)
	profile := filepath.Join(scratch, "profile")
	keyring.MockInit()
	folder := filepath.Join(scratch, "downloads")
	if e = os.Mkdir(folder, 0700); e != nil {
		return e
	}
	fixture := filepath.Join(scratch, "fixture.wav")
	if b, e := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=duration=0.25", fixture).CombinedOutput(); e != nil {
		return fmt.Errorf("fixture: %s: %w", b, e)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/fixture.wav":
			http.ServeFile(w, r, fixture)
		case "/api/tags":
			fmt.Fprintln(w, `{"models":[{"name":"fixture-model:latest"}]}`)
		case "/api/chat", "/new/api/chat":
			var q struct {
				Messages []struct{ Role, Content string }
			}
			if json.NewDecoder(r.Body).Decode(&q) != nil || len(q.Messages) == 0 {
				http.Error(w, "invalid", 400)
				return
			}
			last := q.Messages[len(q.Messages)-1]
			if last.Role == "user" && last.Content == "Continue after switching" {
				for _, msg := range q.Messages {
					if msg.Role == "assistant" && strings.Contains(msg.Content, "Previous tool result") && strings.Contains(msg.Content, "fixture") && r.URL.Path == "/new/api/chat" {
						fmt.Fprintln(w, `{"message":{"content":"Continued with saved results"},"done":true}`)
						return
					}
				}
				http.Error(w, "history was not carried over", 400)
				return
			}
			if last.Role == "user" && last.Content == "Wait for cancellation" {
				fmt.Fprintln(w, `{"message":{"content":"Unfinished response"},"done":false}`)
				w.(http.Flusher).Flush()
				<-r.Context().Done()
				return
			}
			if last.Role == "user" {
				if status := map[string]int{"Check provider 401": 401, "Check provider 404": 404, "Check provider 429": 429}[last.Content]; status != 0 {
					w.WriteHeader(status)
					return
				}
			}
			if last.Role == "user" {
				fmt.Fprintln(w, `{"message":{"tool_calls":[{"function":{"name":"list_downloads","arguments":{}}}]},"done":true}`)
			} else if last.Role == "tool" && strings.Contains(last.Content, "denied") {
				fmt.Fprintln(w, `{"message":{"content":"Action denied"},"done":true}`)
			} else if last.Role == "tool" && strings.Contains(last.Content, "fixture") {
				fmt.Fprintln(w, `{"message":{"content":"Local media verified"},"done":true}`)
			} else {
				http.Error(w, "unexpected result", 400)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	core := backend.New(profile, "")
	initialSize := settings.WindowSize{Width: 1000, Height: 720}
	if e = core.Preferences.Update(func(p *settings.Preferences) error {
		p.Provider = "ollama"
		p.Configs["ollama"] = settings.Config{BaseURL: srv.URL}
		p.Confirm = "always"
		p.WindowSize = &initialSize
		return nil
	}); e != nil {
		return e
	}
	result := make(chan string, 1)
	mux := http.NewServeMux()
	mux.Handle("/", application.AssetFileServerFS(assets))
	mux.HandleFunc("POST /smoke-download-folder", func(w http.ResponseWriter, r *http.Request) {
		e := core.Preferences.Update(func(p *settings.Preferences) error {
			if !p.FolderPrompted || p.Folder != "" {
				return fmt.Errorf("first-run dismissal was not persisted")
			}
			p.Folder = folder
			return nil
		})
		if e != nil {
			http.Error(w, e.Error(), http.StatusConflict)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /smoke-folder-state", func(w http.ResponseWriter, r *http.Request) {
		err := core.Preferences.Update(func(p *settings.Preferences) error {
			p.Folder = folder
			if r.URL.Query().Get("available") != "yes" {
				p.Folder = filepath.Join(profile, "missing")
			}
			return nil
		})
		if err != nil {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/smoke-result", func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(io.LimitReader(r.Body, 2048))
		select {
		case result <- string(b):
		default:
		}
		w.WriteHeader(204)
	})
	build, err := loadBuildInfo()
	if err != nil {
		return err
	}
	expectedToolsJSON, err := json.Marshal(build.BundledTools)
	if err != nil {
		return err
	}
	app, win := desktop.NewApp(core, profile, mux, build)
	var once sync.Once
	win.OnWindowEvent(events.Common.WindowRuntimeReady, func(*application.WindowEvent) {
		once.Do(func() {
			deadline := time.Now().Add(2 * time.Second)
			for {
				width, height := win.Size()
				focused := runtime.GOOS != "darwin" || win.IsFocused()
				if width == initialSize.Width && height == initialSize.Height && focused {
					break
				}
				if time.Now().After(deadline) {
					result <- fmt.Sprintf("startup window size %dx%d, expected %dx%d, focused=%t", width, height, initialSize.Width, initialSize.Height, focused)
					return
				}
				time.Sleep(20 * time.Millisecond)
			}
			win.ExecJS(`(async()=>{
 const $=id=>document.getElementById(id);
 const wait=async(fn,label)=>{for(let i=0;i<300;i++){if(fn())return;await new Promise(r=>setTimeout(r,50))}throw Error(label+' '+($('output')?.innerText||'')+' '+($('aiMessages')?.innerText||''))};
 try{
 await wait(()=>!!window.vidButler,'native adapter');const settings=await window.vidButler.ai.getSettings();if(!settings.ok)throw Error('settings: '+settings.error+' '+location.origin);await wait(()=>document.body?.dataset.mode==='ai','initial mode');
 const expectedTools=` + string(expectedToolsJSON) + `;
 const info=await window.vidButler.getAppInfo();
 if(info.version!==` + fmt.Sprintf("%q", build.Version) + `||info.version!==await window.vidButler.getCurrentVersion()||info.isPackaged||Object.keys(info.bundledTools||{}).length!==Object.keys(expectedTools).length||Object.entries(expectedTools).some(([k,v])=>info.bundledTools?.[k]!==v))throw Error('native app info: '+JSON.stringify(info));
 await wait(()=>$('confirmModal').style.display==='flex','first-run folder prompt');
 if($('confirmSecondaryBtn').hidden)throw Error('folder picker choice missing');
 const api=window.vidButler, checkAppUpdate=api.checkAppUpdate, openExternal=api.openExternal;
 const releaseUrl=info.repository+'/releases/tag/v999.0.0';
 let openedRelease='';
 try {
  api.checkAppUpdate=async onLaunch=>{
   if(onLaunch!==true)throw Error('expected a launch update check');
   return {supported:true,installSupported:false,hasUpdate:true,currentVersion:info.version,version:'999.0.0',releaseUrl,releaseNotes:'Launch update fixture'};
  };
  api.openExternal=async url=>{openedRelease=url;return true};
  $('confirmCancelBtn').click();
  await wait(()=>$('updateModal').style.display==='flex','launch update prompt');
  if($('updateModalLatestVersion').textContent!=='999.0.0'||$('updateModalNotes').textContent!=='Launch update fixture'||
   $('updateModalActionBtn').textContent!==window.UiLanguage.text('openReleases'))throw Error('launch update release details');
  $('updateModalActionBtn').click();
  await wait(()=>openedRelease===releaseUrl,'open release from launch update');
 } finally {
  api.checkAppUpdate=checkAppUpdate;
  api.openExternal=openExternal;
 }
 $('appInfoBtn').click();await wait(()=>$('appInfoModal').style.display==='flex','About dialog');
 if($('appInfoVersion').textContent!=='v'+info.version||$('appInfoDeveloper').textContent!==info.developer||$('appInfoDeveloper').getAttribute('href')!=='https://michifumi.de/'||$('appInfoGithubLink').textContent!=='Shawshank01/VidButler-GO'||$('checkDependenciesBtn').style.display==='none'||$('bundledToolsSection').style.display==='none'||$('toolVerYtdlp').textContent!==expectedTools['yt-dlp']||$('toolVerFfmpeg').textContent!==expectedTools.ffmpeg||$('toolVerFfprobe')||$('toolVerDeno').textContent!==expectedTools.deno)throw Error('About dialog metadata');
 let openedDeveloper='';
 try {
  api.openExternal=async url=>{openedDeveloper=url;return true};
  $('appInfoDeveloper').click();
  await wait(()=>openedDeveloper==='https://michifumi.de/','open developer site from About dialog');
 } finally {
  api.openExternal=openExternal;
 }
 $('appInfoDoneBtn').click();
 for(let i=0;i<100&&(await window.vidButler.getSettings()).initialDownloadFolder;i++)await new Promise(r=>setTimeout(r,50));
 if(!(await fetch('/smoke-download-folder',{method:'POST'})).ok)throw Error('dismiss folder setup');
 $('downloadFolder').value=(await window.vidButler.getSettings()).downloadFolder;
 const folderBefore=$('downloadFolder').value;
 const pickFolder=window.vidButler.chooseFolder, saveClassic=window.vidButler.setSettings, showAlert=window.alert;
 try {
  let warning='', settingsWrites=0;
  window.alert=message=>{warning=message};
  window.vidButler.setSettings=async()=>{settingsWrites++};
  window.vidButler.chooseFolder=async()=>{throw Error('picker fixture failed')};
  await window.chooseFolder();
  if(!warning.includes('picker fixture failed')||$('downloadFolder').value!==folderBefore)throw Error('picker rejection was not reported');
  window.vidButler.chooseFolder=async()=>folderBefore+'/picked';
  await window.chooseFolder();
  if($('downloadFolder').value!==folderBefore+'/picked'||settingsWrites)throw Error('picker result was not used directly');
 } finally {
  window.vidButler.chooseFolder=pickFolder;
  window.vidButler.setSettings=saveClassic;
  window.alert=showAlert;
  $('downloadFolder').value=folderBefore;
 }
 const deps=await window.vidButler.checkDependencies();
 if(typeof deps.dependencies?.find(d=>d.name==='ffmpeg')?.hasSubtitlesFilter!=='boolean')throw Error('missing FFmpeg subtitle filter check');
 $('aiSettingsBtn').click();await wait(()=>$('aiSettingsModal').style.display==='flex','settings');
 const providerOrder=Array.from($('aiProviderSelect').options,option=>option.value).join(',');
 if(providerOrder!=='cohere,gemini,vertex-ai,xai,ollama,openai-compatible')throw Error('provider order: '+providerOrder);
 const batchStyle=getComputedStyle($('aiTranscriptInputChars')),modelStyle=getComputedStyle($('aiModelInput'));
 for(const property of ['backgroundColor','color','borderRadius','height','width']){
  if(batchStyle[property]!==modelStyle[property])throw Error('transcript batch field '+property);
 }
 $('aiModelInput').value='fixture-model';$('aiTestBtn').click();
 await wait(()=>$('aiTestResult').textContent.includes('Model "fixture-model" is available.'),'connection test details');
 $('aiSettingsCancelBtn').click();
 $('modeClassicBtn').click();await wait(()=>document.body.dataset.mode==='classic','classic mode');
 if($('subtitlePosition').value!=='bottom'||(await window.vidButler.getSettings()).subtitlePosition!=='bottom')throw Error('default subtitle position');
 const saveError=await window.vidButler.setSettings({downloadFolder:folderBefore+'/rejected'}).then(()=>'',String);
 if(!saveError.includes('choose the folder using the native picker'))throw Error('expected settings rejection: '+saveError);
 $('url').value=` + fmt.Sprintf("%q", srv.URL+"/fixture.wav") + `;
 $('action').value='List Formats';$('runCommandBtn').click();
 await wait(()=>$('action').value==='Download (Custom Format)','format listing');
 const table=$('output');
 if(!table.textContent.includes(window.UiLanguage.text('runningCommand'))||!table.textContent.includes('[info] Available formats for fixture:\n')||!table.textContent.includes('RESOLUTION')||!table.textContent.includes('wav')||getComputedStyle(table).whiteSpace!=='pre-wrap')throw Error('format table: '+$('output').textContent);
 $('action').value='Download Video (Best Quality)';$('action').dispatchEvent(new Event('change'));$('runCommandBtn').click();
 await wait(()=>$('output').innerText.includes('fixture')&&$('output').innerText.includes('.wav'),'classic download');
 const origRunCommand=api.runCommand, origReEncode=api.reEncodeFiles, origDeleteTemp=api.deleteTemporaryFiles, origProgress=api.onProgress;
 try {
  let deletedFiles=[];
  let listening=false;
  api.onProgress=callback=>{
   const unsubscribe=origProgress(callback);
   listening=true;
   return ()=>{unsubscribe();listening=false};
  };
  api.runCommand=async()=>({success:true,cancelled:false,output:'fixture.webm\n',error:'',reencodeFiles:['fixture.webm']});
  api.reEncodeFiles=async files=>({success:files.length===1 && files[0]==="fixture.webm",cancelled:false,message:'Re-encoded fixture.mp4',tmpFiles:['fixture.webm'],existingFiles:[]});
  api.deleteTemporaryFiles=async(paths)=>{deletedFiles=paths};
  $('action').value='Download & Re-encode as high quality MP4 (H.264/AAC)';$('action').dispatchEvent(new Event('change'));$('runCommandBtn').click();
  await wait(()=>$('confirmModal').style.display==='flex','re-encode confirmation');
  if(!listening)throw Error('download progress detached before re-encode');
  $('confirmAcceptBtn').click();
  await wait(()=>$('cleanupModal').open,'re-encode cleanup modal');
  $('deleteFilesBtn').click();
  await wait(()=>$('output').querySelector('.completion-hint.success')?.textContent.includes(window.UiLanguage.text('encodeDone'))&&$('cancelActionControls').style.display==='none','re-encode completion banner');
  if(listening)throw Error('download progress still attached after re-encode');
  if(!deletedFiles.includes('fixture.webm')||$('output').textContent.includes(window.UiLanguage.text('downloadDone'))||$('output').querySelectorAll('.completion-hint').length!==1)throw Error('re-encode output banners: '+$('output').innerText);
 } finally {
  api.runCommand=origRunCommand;
  api.reEncodeFiles=origReEncode;
  api.deleteTemporaryFiles=origDeleteTemp;
  api.onProgress=origProgress;
 }
 const missingSubtitle=await window.vidButler.downloadSubtitle($('url').value,'en','manual');
 if(missingSubtitle.success||missingSubtitle.errorKind!=='subtitle_unavailable')throw Error('missing subtitle: '+JSON.stringify(missingSubtitle));
 const listing=await window.vidButler.listSubtitles($('url').value);
 if(!listing.success||listing.error!==false||listing.message!==''||listing.subtitles.length!==0)throw Error('empty subtitle listing: '+JSON.stringify(listing));
 const origListSubtitles=api.listSubtitles;
 try {
  api.listSubtitles=async (...args)=>{
   if(args.length!==1||args[0]!==$('url').value)throw Error('unexpected subtitle arguments');
   return {...listing,subtitles:[{code:'en',name:'English',type:'manual'}]};
  };
  for(const [action,key] of [['Download Subtitles','subtitleDownloadCancelled'],['Download & Add Hardsub','subtitleSelectionCancelled']]){
   $('action').value=action;$('action').dispatchEvent(new Event('change'));$('runCommandBtn').click();
   await wait(()=>$('subtitleModal').style.display==='flex',action+' selector');
   $('cancelSubtitleBtn').click();
   await wait(()=>$('output').innerText===window.UiLanguage.text(key),action+' cancellation');
  }
 } finally {
  api.listSubtitles=origListSubtitles;
 }
 $('url').value=new URL('/unavailable-video',$('url').value).href;
 const listingFailure=await window.vidButler.listSubtitles($('url').value);
 if(listingFailure.success||listingFailure.error!==true||!listingFailure.message||listingFailure.subtitles.length!==0)throw Error('subtitle listing failure: '+JSON.stringify(listingFailure));
 $('action').value='Download Subtitles';$('action').dispatchEvent(new Event('change'));$('runCommandBtn').click();
 await wait(()=>$('output').innerText===window.UiLanguage.text('listSubtitlesError',{detail:listingFailure.message}),'localized subtitle listing error');
 if($('output').querySelector('.completion-hint.error'))throw Error('unexpected download failure banner');
 $('modeAiBtn').click();await wait(()=>document.body.dataset.mode==='ai','AI mode');
 $('aiInput').value='List the downloads';$('aiSendBtn').click();await wait(()=>$('aiConfirmModal').style.display==='flex','confirmation');
 $('aiConfirmAllowBtn').click();await wait(()=>$('aiMessages').innerText.includes('Local media verified'),'final reply');
 await wait(()=>$('aiMessages').querySelector('.ai-step-detail')?.textContent===window.UiLanguage.text('fileCount',{count:1}),'AI file-count summary');
 await wait(()=>!$('aiSendBtn').disabled,'turn completed');
 if([...$('aiMessages').querySelectorAll('.ai-msg.assistant')].filter(el=>el.textContent.includes('Local media verified')).length!==1)throw Error('expected one final assistant reply');
 $('aiInput').value='Ask again';$('aiSendBtn').click();await wait(()=>$('aiConfirmModal').style.display==='flex','deny dialog');$('aiConfirmDenyBtn').click();await wait(()=>$('aiMessages').innerText.includes('Action denied'),'denial');
 await wait(()=>!$('aiSendBtn').disabled,'denial completed');$('aiInput').value='Wait for cancellation';$('aiSendBtn').click();
 await wait(()=>$('aiMessages').innerText.includes('Unfinished response'),'streaming before cancellation');
 $('aiStopBtn').click();await wait(()=>!$('aiSendBtn').disabled,'turn cancelled');
 if($('aiMessages').lastElementChild?.textContent!==window.UiLanguage.text('aiStopped')||$('aiMessages').querySelector('.ai-msg.error')||$('aiMessages').innerText.includes('Unfinished response'))throw Error('cancellation summary');
 const errorBubbles=()=>$('aiMessages').querySelectorAll('.ai-msg.error');
 const checkError=async(ask,label,button)=>{
  const count=errorBubbles().length;
  $('aiInput').value=ask;$('aiSendBtn').click();
  await wait(()=>errorBubbles().length===count+1&&!$('aiSendBtn').disabled,ask);
  const bubble=errorBubbles()[count];
  if(!bubble.textContent.includes(label)||button&&bubble.querySelector('button')?.textContent!==button)throw Error('unexpected error banner '+bubble.textContent);
  return bubble;
 };
 if(!(await fetch('/smoke-folder-state',{method:'POST'})).ok)throw Error('set missing folder');
 await checkError('Check missing folder',window.UiLanguage.text('missingAiFolder'),window.UiLanguage.text('chooseDownloadFolder'));
 if(!(await fetch('/smoke-folder-state?available=yes',{method:'POST'})).ok)throw Error('restore folder');
 const auth=await checkError('Check provider 401','HTTP 401',window.UiLanguage.text('openAiSettings'));
 auth.querySelector('button').click();await wait(()=>$('aiSettingsModal').style.display==='flex','error opens settings');$('aiSettingsCancelBtn').click();
 await checkError('Check provider 404','HTTP 404',window.UiLanguage.text('openAiSettings'));
 await checkError('Check provider 429',window.UiLanguage.text('classicTip'));
 const openAiSettings=async()=>{ $('aiSettingsBtn').click();await wait(()=>$('aiSettingsModal').style.display==='flex','open provider settings'); };
 const chooseHistory=(value)=>$('aiHistorySwitch').querySelector('[value="'+value+'"]').click();
 const server=` + fmt.Sprintf("%q", srv.URL) + `;
 await openAiSettings();$('aiModelInput').value='replacement-model';$('aiModelInput').dispatchEvent(new Event('input'));
 $('aiTranscriptInputChars').value='12000';$('aiTranscriptInputChars').dispatchEvent(new Event('input'));$('aiSettingsSaveBtn').click();
 await wait(()=>$('aiSettingsModal').style.display==='none','save same-server model');
 if($('aiHistorySwitch').open || !$('aiMessages').innerText.includes('Local media verified'))throw Error('same-server model switch lost chat');
 await openAiSettings();
 if($('aiTranscriptInputChars').value!=='12000')throw Error('transcript override was not restored');
 $('aiModelInput').value='other-model';$('aiModelInput').dispatchEvent(new Event('input'));
 if($('aiTranscriptInputChars').value!=='')throw Error('transcript override leaked to another model');
 $('aiModelInput').value='replacement-model';$('aiModelInput').dispatchEvent(new Event('input'));
 if($('aiTranscriptInputChars').value!=='12000')throw Error('transcript override was not restored for the model');
 $('aiBaseUrlInput').value=server+'/new';$('aiBaseUrlInput').dispatchEvent(new Event('input'));
 if($('aiTranscriptInputChars').value!=='')throw Error('transcript override leaked to another server');
 $('aiSettingsSaveBtn').click();
 await wait(()=>$('aiHistorySwitch').open,'server switch choice');chooseHistory('cancel');
 await wait(()=>!$('aiSettingsSaveBtn').disabled,'cancelled switch');
 if((await window.vidButler.ai.getSettings()).settings.providers.ollama.baseUrl!==server)throw Error('cancelled server was saved');
 $('aiSettingsSaveBtn').click();await wait(()=>$('aiHistorySwitch').open,'continue on new server');chooseHistory('continue');
 await wait(()=>$('aiSettingsModal').style.display==='none','saved server change');
 $('aiInput').value='Continue after switching';$('aiSendBtn').click();
 await wait(()=>$('aiMessages').innerText.includes('Continued with saved results')&&!$('aiSendBtn').disabled,'retained tool results');
 await openAiSettings();$('aiBaseUrlInput').value=server;$('aiSettingsSaveBtn').click();
 await wait(()=>$('aiHistorySwitch').open,'fresh-chat choice');chooseHistory('fresh');
 await wait(()=>$('aiSettingsModal').style.display==='none','saved fresh start');
 if($('aiMessages').innerText.includes('Continued with saved results'))throw Error('fresh start left the old conversation visible');
 const key='native-smoke-credential';const saved=await window.vidButler.ai.setApiKey('cohere',key);
 if(!saved.ok||!saved.settings.providers.cohere.hasApiKey||JSON.stringify(saved).includes(key))throw Error('key status');
 const removed=await window.vidButler.ai.removeApiKey('cohere');if(!removed.ok||removed.settings.providers.cohere.hasApiKey)throw Error('key removal');
 await fetch('/smoke-result',{method:'POST',body:'ok'});
 }catch(e){await fetch('/smoke-result',{method:'POST',body:String(e)})}
 })()`)
		})
	})
	var outcome string
	finalSize := settings.WindowSize{Width: 1040, Height: 750}
	quit := make(chan struct{})
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 70*time.Second)
		defer cancel()
		select {
		case outcome = <-result:
		case <-ctx.Done():
			outcome = "window smoke timed out"
		}
		if outcome == "ok" {
			resized := settings.WindowSize{Width: 1020, Height: 740}
			win.SetSize(resized.Width, resized.Height)
			deadline := time.Now().Add(3 * time.Second)
			for {
				p, err := core.Preferences.Read()
				if err == nil && p.WindowSize != nil && *p.WindowSize == resized {
					break
				}
				if time.Now().After(deadline) {
					outcome = "resize was not saved while the window was open"
					break
				}
				time.Sleep(20 * time.Millisecond)
			}
		}
		if outcome == "ok" && runtime.GOOS == "darwin" {
			if err := checkNativeRelaunch(win, profile); err != nil {
				outcome = err.Error()
			}
		}
		fmt.Println("Native renderer outcome:", outcome)
		srv.Close()
		if outcome != "ok" {
			os.RemoveAll(profile)
			os.Exit(1)
		}
		win.SetSize(finalSize.Width, finalSize.Height)
		app.Quit()
		close(quit)
	}()
	if e = app.Run(); e != nil {
		return e
	}
	<-quit
	if outcome != "ok" {
		return fmt.Errorf("native smoke: %s", outcome)
	}
	p, err := core.Preferences.Read()
	if err != nil || p.WindowSize == nil || *p.WindowSize != finalSize {
		return fmt.Errorf("native smoke: resized window was not saved on quit: %v, %v", p.WindowSize, err)
	}
	return nil
}
