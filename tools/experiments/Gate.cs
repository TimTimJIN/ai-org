using System;
class Gate {
    static void Main() {
        var s = Console.In.ReadToEnd().ToCharArray();
        for(int i=0; i<s.Length; i++) {
            int x=s[i];
            s[i]=(x&1)==0 ? '0' : (x&2)==0 ? '1' : (x&4)!=0 ? '2' : '0';
        }
        Console.Write(s);
    }
}
