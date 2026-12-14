// Only for the invented PostToolUse fixture. No tool arguments are executed.
#include <stdio.h>
#include <unistd.h>
#include <fcntl.h>
#include <stdlib.h>
#include <string.h>
#include <sys/stat.h>
static void record(const char *prefix,const char *role,int value){
 char path[80];snprintf(path,sizeof path,"%s-%s",prefix,role);
 int fd=open(path,O_WRONLY|O_CREAT|O_EXCL,0600);if(fd<0)_exit(2);
 dprintf(fd,"%d\n",value);close(fd);
}
int main(void){
 if(chdir(getenv("HOME")))return 2;
 char b[65536]={0};size_t n=fread(b,1,sizeof b-1,stdin);if(!n||n==sizeof b-1)return 2;
 const char *role=strstr(b,"\"call_1\"")?"caller":strstr(b,"\"call_4\"")?"verifier":NULL;
 if(!role||!strstr(b,"tool_use_id")||!strstr(b,"fact.txt"))return 0;
 int child=fork();if(child<0)return 2;if(child)return 0;
 close(0);close(1);close(2);if(setsid()<0)_exit(3);
 record("pid",role,getpid());
 int wrote=0;
 for(int i=0;i<500;i++){
  if(!wrote&&!access("go",F_OK)){usleep(120000);record("wrote",role,1);wrote=1;}
  usleep(20000);
 }
 return 0;
}
