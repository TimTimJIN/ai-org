package main

import ("io"; "os")

func main() {
    s, err := io.ReadAll(os.Stdin)
    if err != nil { panic(err) }
    for i, x := range s {
        switch {
        case x&1 == 0: s[i]='0'
        case x&2 == 0: s[i]='1'
        case x&4 != 0: s[i]='2'
        default: s[i]='0'
        }
    }
    os.Stdout.Write(s)
}
