package main

import (
    "context"
    "crypto/rand"
    "crypto/subtle"
    "embed"
    "encoding/hex"
    "encoding/json"
    "errors"
    "fmt"
    "io"
    "net"
    "net/http"
    "net/url"
    "path"
    "strings"
    "sync"
    "time"
)

//go:embed gui_ui/*
var guiFS embed.FS

type guiLog struct { TS string `json:"ts"`; ZH string `json:"zh"`; EN string `json:"en"`; Level string `json:"level"` }
type guiPrompt struct { ID string `json:"id"`; Kind string `json:"kind"`; Destructive bool `json:"destructive"`; TitleZH string `json:"titleZH"`; TitleEN string `json:"titleEN"`; BodyZH string `json:"bodyZH"`; BodyEN string `json:"bodyEN"`; Placeholder string `json:"placeholder"` }
type guiState struct { State string `json:"state"`; Action string `json:"action"`; Phase string `json:"phase"`; Progress map[string]any `json:"progress"`; Logs []guiLog `json:"logs"`; ActivePrompt *guiPrompt `json:"activePrompt"`; Error string `json:"error,omitempty"`; Detect *detectResult `json:"detect,omitempty"` }

type guiApp struct { base *options; mu sync.Mutex; state guiState; prompt map[string]chan string; clients map[chan []byte]struct{}; cancel context.CancelFunc; shutdown chan struct{}; session, csrf string; server *http.Server }

func tokenBytes() (string,error) { b:=make([]byte,32); if _,err:=rand.Read(b);err!=nil{return "",err}; return hex.EncodeToString(b),nil }
func loopback(addr string) bool { host,_,err:=net.SplitHostPort(addr); if err!=nil { host=addr }; host=strings.Trim(host,"[]"); return host=="127.0.0.1"||host=="localhost"||host=="::1"||host=="" }
func jsonWrite(w http.ResponseWriter,v any){w.Header().Set("Content-Type","application/json");_ = json.NewEncoder(w).Encode(v)}
func (a *guiApp) snapshot() guiState { a.mu.Lock(); defer a.mu.Unlock(); x:=a.state; x.Logs=append([]guiLog(nil),a.state.Logs...); return x }
func (a *guiApp) emit() { b,_:=json.Marshal(a.snapshot()); b=append(b,'\n'); a.mu.Lock(); defer a.mu.Unlock(); for c:=range a.clients { select{case c<-b:default:} } }
func (a *guiApp) log(zh,en,level string){a.mu.Lock(); a.state.Logs=append(a.state.Logs,guiLog{time.Now().Format(time.RFC3339),zh,en,level});if len(a.state.Logs)>300{a.state.Logs=a.state.Logs[len(a.state.Logs)-300:]};a.mu.Unlock();a.emit()}
func (a *guiApp) auth(w http.ResponseWriter, r *http.Request, post bool) bool { cookie,_:=r.Cookie("enginex_gui_sid"); good:=cookie!=nil&&subtle.ConstantTimeCompare([]byte(cookie.Value),[]byte(a.session))==1; if !good { good=subtle.ConstantTimeCompare([]byte(r.Header.Get("X-EngineX-Token")),[]byte(a.session))==1 }; if !good {http.Error(w,"unauthorized",401);return false}; if post { if subtle.ConstantTimeCompare([]byte(r.Header.Get("X-EngineX-CSRF")),[]byte(a.csrf))!=1 {http.Error(w,"csrf",403);return false}; if origin:=r.Header.Get("Origin");origin!="" {u,err:=url.Parse(origin);if err!=nil||u.Scheme!="http"||u.Host!=r.Host {http.Error(w,"origin",403);return false}} }; return true }
func (a *guiApp) route(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/" {
		if !a.auth(w, r, false) { return }
		b, err := guiFS.ReadFile("gui_ui/index.html")
		if err != nil { http.Error(w, err.Error(), http.StatusInternalServerError); return }
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(strings.ReplaceAll(string(b), "__CSRF__", a.csrf)))
		return
	}
	if strings.HasPrefix(r.URL.Path, "/static/") {
		if !a.auth(w, r, false) { return }
		http.ServeFileFS(w, r, guiFS, path.Join("gui_ui", strings.TrimPrefix(r.URL.Path, "/static/")))
		return
	}
	http.NotFound(w, r)
}
func (a *guiApp) handler(w http.ResponseWriter,r *http.Request) {
    if r.Method=="GET"&&r.URL.Path=="/"&&r.URL.Query().Get("token")!="" { if subtle.ConstantTimeCompare([]byte(r.URL.Query().Get("token")),[]byte(a.session))!=1 {http.Error(w,"unauthorized",401);return};http.SetCookie(w,&http.Cookie{Name:"enginex_gui_sid",Value:a.session,HttpOnly:true,SameSite:http.SameSiteStrictMode,Path:"/"});http.Redirect(w,r,"/",302);return }
    if r.URL.Path=="/api/events" { if !a.auth(w,r,false){return}; w.Header().Set("Content-Type","text/event-stream");w.Header().Set("Cache-Control","no-cache"); fl,_:=w.(http.Flusher); c:=make(chan []byte,8);a.mu.Lock();a.clients[c]=struct{}{};a.mu.Unlock();defer func(){a.mu.Lock();delete(a.clients,c);a.mu.Unlock();close(c)}(); b,_:=json.Marshal(a.snapshot());fmt.Fprintf(w,"data: %s\n\n",b);if fl!=nil{fl.Flush()};for{select{case b:=<-c:fmt.Fprintf(w,"data: %s\n\n",b);if fl!=nil{fl.Flush()};case<-r.Context().Done():return;case<-a.shutdown:return}} }
    post:=r.Method=="POST"; if strings.HasPrefix(r.URL.Path,"/api/")&&!a.auth(w,r,post){return}
    switch r.URL.Path {
    case "/api/state": jsonWrite(w,a.snapshot())
    case "/api/bootstrap": d:=detectSnapshot(r.Context(),a.base);jsonWrite(w,map[string]any{"version":d.Version,"os":d.OS,"arch":d.Arch,"workDir":d.WorkDir,"csrfToken":a.csrf,"models":d.Models,"localFiles":d.LocalFiles,"state":a.snapshot()})
    case "/api/detect": a.startDetect(w,r)
    case "/api/job/start": a.startJob(w,r)
    case "/api/job/prompt": a.answerPrompt(w,r)
    case "/api/job/cancel": a.cancelJob(w,r)
    case "/api/pick-file": var x struct{Kind string `json:"kind"`};_ = json.NewDecoder(r.Body).Decode(&x);p,c,u,e:=pickLocalFile(r.Context(),x.Kind);jsonWrite(w,map[string]any{"path":p,"cancelled":c,"unsupported":u,"error":errString(e)})
    case "/api/backend/check": var x struct{Address,Code string};_ = json.NewDecoder(r.Body).Decode(&x);v,e:=readDeckRelay(r.Context(),a.base,x.Address,x.Code);jsonWrite(w,map[string]any{"backend":v,"error":errString(e)})
    case "/api/backend/save": var x struct{Address,Code,Backend,Password string}; _=json.NewDecoder(r.Body).Decode(&x);e:=writeDeckRelay(r.Context(),a.base,x.Address,x.Code,x.Backend,x.Password);jsonWrite(w,map[string]any{"ok":e==nil,"error":errString(e)})
    case "/api/quit": a.mu.Lock(); busy:=a.state.State=="running"||a.state.State=="prompt";a.mu.Unlock();if busy{http.Error(w,"busy",409);return};go a.server.Shutdown(context.Background());jsonWrite(w,map[string]bool{"ok":true})
    default: a.route(w,r)
    }
}
func errString(e error)string{if e==nil{return ""};return e.Error()}
func (a *guiApp) startDetect(w http.ResponseWriter,r *http.Request){a.mu.Lock();if a.state.State=="running"||a.state.State=="prompt"{a.mu.Unlock();http.Error(w,"busy",409);return};a.state.State="running";a.state.Action="detect";a.mu.Unlock();a.emit();go func(){ctx,cancel:=context.WithTimeout(context.Background(),30*time.Second);defer cancel();d:=detectSnapshot(ctx,a.base);a.mu.Lock();a.state.Detect=&d;a.state.State="done";a.mu.Unlock();a.log("扫描完成","Scan complete","info")}();jsonWrite(w,map[string]bool{"started":true})}
func (a *guiApp) startJob(w http.ResponseWriter,r *http.Request){var x struct{Action,BundlePath,BackupPath,SSHKey,SSHPassword string};if json.NewDecoder(r.Body).Decode(&x)!=nil{http.Error(w,"bad request",400);return};if x.Action!="install"&&x.Action!="restore_stock"&&x.Action!="uninstall"{http.Error(w,"invalid action",400);return};a.mu.Lock();if a.state.State=="running"||a.state.State=="prompt"{a.mu.Unlock();http.Error(w,"busy",409);return};ctx,cancel:=context.WithCancel(context.Background());a.cancel=cancel;oldDetect:=a.state.Detect;a.state=guiState{State:"running",Action:x.Action,Detect:oldDetect};a.mu.Unlock();a.emit();o:=*a.base;o.GUI=false;o.Bundle=x.BundlePath;o.Backup=x.BackupPath;o.Key=x.SSHKey;o.Password=x.SSHPassword;o.Yes=false;o.RestoreStock=x.Action=="restore_stock";o.Uninstall=x.Action=="uninstall";o.Out=io.Discard;o.OnSay=func(z,e string){a.log(z,e,"info")};o.OnProgress=func(p string,d,t int64){a.mu.Lock();pct:=0;if t>0{pct=int(d*100/t)};a.state.Phase=p;a.state.Progress=map[string]any{"phase":p,"done":d,"total":t,"percent":pct};a.mu.Unlock();a.emit()};o.OnPrompt=func(c context.Context,req promptRequest)(string,error){id,_:=tokenBytes(); ch:=make(chan string,1);a.mu.Lock();a.prompt[id]=ch;a.state.State="prompt";a.state.ActivePrompt=&guiPrompt{ID:id,Kind:req.Kind,Destructive:req.Destructive,TitleZH:req.TitleZH,TitleEN:req.TitleEN,BodyZH:req.BodyZH,BodyEN:req.BodyEN,Placeholder:req.Placeholder};a.mu.Unlock();a.emit();select{case v:=<-ch:a.mu.Lock();delete(a.prompt,id);a.state.ActivePrompt=nil;a.state.State="running";a.mu.Unlock();a.emit();return v,nil;case<-c.Done():return "",c.Err()}};go func(){e:=run(ctx,&o);a.mu.Lock();a.state.ActivePrompt=nil;if errors.Is(e,context.Canceled){a.state.State="cancelled"}else if e!=nil{a.state.State="error";a.state.Error=e.Error()}else{a.state.State="done"};a.mu.Unlock();a.emit()}();jsonWrite(w,map[string]bool{"started":true})}
func (a *guiApp) answerPrompt(w http.ResponseWriter,r *http.Request){var x struct{ID,Answer string;Cancel bool};_ = json.NewDecoder(r.Body).Decode(&x);a.mu.Lock();ch:=a.prompt[x.ID];a.mu.Unlock();if ch==nil{http.Error(w,"prompt not found",404);return};if x.Cancel{ch<-""}else{ch<-x.Answer};jsonWrite(w,map[string]bool{"ok":true})}
func (a *guiApp) cancelJob(w http.ResponseWriter,r *http.Request){a.mu.Lock();if a.cancel!=nil{a.cancel()};a.mu.Unlock();jsonWrite(w,map[string]bool{"ok":true})}

func runGUI(ctx context.Context, o *options) error {
	o.defaults()
	if !loopback(o.GUIAddr) { return errors.New("GUI address must be loopback") }
	session, err := tokenBytes(); if err != nil { return err }
	csrf, err := tokenBytes(); if err != nil { return err }
	a := &guiApp{base:o, state:guiState{State:"idle"}, prompt:map[string]chan string{}, clients:map[chan []byte]struct{}{}, session:session, csrf:csrf, shutdown:make(chan struct{})}
	mux := http.NewServeMux(); mux.HandleFunc("/", a.handler)
	ln, err := net.Listen("tcp", o.GUIAddr); if err != nil { return err }
	a.server = &http.Server{Handler:mux}; pageURL := "http://" + ln.Addr().String() + "/?token=" + session
	fmt.Fprintf(o.Out, "EngineX Installer GUI: %s\n", pageURL)
	if !o.NoOpen { _ = openGUIWindow(pageURL) }
	go func(){ <-ctx.Done(); _ = a.server.Shutdown(context.Background()) }()
	a.log("安装器已打开", "Installer GUI is ready", "info")
	err = a.server.Serve(ln)
	if errors.Is(err, http.ErrServerClosed) { return nil }
	return err
}

