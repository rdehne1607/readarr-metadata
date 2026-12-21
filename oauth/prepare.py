"""Apply the confidential client to the pinned Hardcover command before compiling."""
from pathlib import Path
import shutil
folder=Path(__file__).parent
cmd=Path("cmd/rghc")
for src in folder.glob("*.go"):
    shutil.copy2(src,cmd/src.name)
p=cmd/"main.go"
s=p.read_text().replace('\t"bytes"\n','')
s=s[:s.index('\tUpstream string')]+s[s.index('\n}',s.index('\tUpstream string')):]
s=s[:s.index('\tif len(s.HardcoverAuthFile)')]+"""
    oauth, err := newClient(ctx, s.DSN())
    if err != nil {return err}
    admin := &http.Server{Addr:":8790",Handler:oauth,ReadHeaderTimeout:10*time.Second,WriteTimeout:30*time.Second}
    go func(){
        if err:=admin.ListenAndServe();err!=nil && !errors.Is(err,http.ErrServerClosed) {
            slog.Error("OAuth listener failed")
            os.Exit(1)
        }
    }()
    hcClient := &http.Client{Transport:oauth,Timeout:45*time.Second,CheckRedirect:noRedirect}

"""+s[s.index('\tgql, err :='):]
assert 'HARDCOVER_AUTH' not in s

# The pinned batcher emits one top-level alias per subscriber. Keep the
# account's ten-field burst limit even for large concurrent search fan-outs.
original = 'hcClient, time.Second, 25 /* Not sure about this */, reg)'
if s.count(original) != 1:
    raise RuntimeError("Review the upstream Hardcover batcher before updating")
p.write_text(s.replace(original, 'hcClient, time.Second, hardcoverBatchLimit, reg)'))

for src in (folder/"internal").glob("*.go"):
    shutil.copy2(src,Path("internal")/src.name)
getter=Path("internal/hardcover.go")
s=getter.read_text().replace('\t"sync"\n','')
start=s.index('\twg := sync.WaitGroup{}',s.index('func (g *HCGetter) Search('))
end=s.index('\n}',start)
getter.write_text(s[:start]+'''    var rows []SearchResource
    for len(workIDs)>0 {
        n:=min(15,len(workIDs))
        page,err:=g.searchPage(ctx,workIDs[:n])
        if err!=nil{return nil,err}
        rows=append(rows,page...)
        workIDs=workIDs[n:]
    }
    return rows,nil'''+s[end:])
