package main
import("fmt";"io";"net/http";"os";"os/exec";"syscall";"time";"unsafe")
func ioctl(fd uintptr,op uintptr,p unsafe.Pointer){_,_,e:=syscall.Syscall(syscall.SYS_IOCTL,fd,op,uintptr(p));if e!=0{panic(e)}}
func main(){m,e:=os.OpenFile("/dev/ptmx",os.O_RDWR|syscall.O_NOCTTY,0);if e!=nil{panic(e)}; var unlock int32;ioctl(m.Fd(),0x40045431,unsafe.Pointer(&unlock));var n uint32;ioctl(m.Fd(),0x80045430,unsafe.Pointer(&n));s,e:=os.OpenFile(fmt.Sprintf("/dev/pts/%d",n),os.O_RDWR|syscall.O_NOCTTY,0);if e!=nil{panic(e)};c:=exec.Command("/fixture/app-linux","terminal");c.Stdin=s;c.Stdout=s;c.Stderr=s;c.SysProcAttr=&syscall.SysProcAttr{Setsid:true,Setctty:true,Ctty:0};if e=c.Start();e!=nil{panic(e)};s.Close();fmt.Println("GUEST child pid",c.Process.Pid)
for i:=0;i<80;i++{r,e:=http.Get("http://127.0.0.1:18765/status?id=terminal-job");if e==nil{b,_:=io.ReadAll(r.Body);r.Body.Close();if r.StatusCode==200{fmt.Printf("GUEST before hangup %s",b);break}};if i==79{panic("approval absent")};time.Sleep(100*time.Millisecond)}
fmt.Println("GUEST closing PTY master");m.Close();fmt.Println("GUEST child wait",c.Wait());b,e:=os.ReadFile("/tmp/terminal-hup.txt");fmt.Printf("GUEST signal marker %q err=%v\n",b,e)
}
