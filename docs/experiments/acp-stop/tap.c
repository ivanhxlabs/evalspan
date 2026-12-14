// Diagnostic only. Copy the CLI's stdout into a trial-local FIFO and forward unchanged.
#include <assert.h>
#include <fcntl.h>
#include <stdlib.h>
#include <string.h>
#include <sys/wait.h>
#include <unistd.h>
static void send_all(int fd,const char *s,ssize_t n) {
 while(n>0){ssize_t k=write(fd,s,n);assert(k>0);s+=k;n-=k;}
}
int main(int argc, char **argv){
 argv[0]=getenv("TEST_CLI"); assert(argv[0]);
 if(argc<2 || !getenv("TEST_FIFO")) return 1;
 int stream=0;for(int i=1;i<argc;i++)if(!strcmp(argv[i],"stream-json"))stream=1;
 if(!stream){execv(argv[0],argv);return 127;}
 int pair[2];assert(pipe(pair)==0);pid_t child=fork();assert(child>=0);
 if(!child){close(pair[0]);assert(dup2(pair[1],1)==1);close(pair[1]);execv(argv[0],argv);_exit(127);}
 close(pair[1]);int out=open(getenv("TEST_FIFO"),O_WRONLY);assert(out>=0);
 char buf[8192];ssize_t n;while((n=read(pair[0],buf,sizeof buf))>0){send_all(out,buf,n);send_all(1,buf,n);}assert(!n);
 int st;assert(waitpid(child,&st,0)==child);return WIFEXITED(st)?WEXITSTATUS(st):1;
}
