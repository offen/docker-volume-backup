# Contribution Guidelines

Thanks for considering contributing to this repository.
To make this an enjoyable experience for everyone, here are a few thoughts on how and what to contribute.
**Please make to sure to read all of this yourself (the human form)** before opening a PR.

## What to contribute

Fixing bugs or updating the documentation is always welcome.
Open a Pull Request explaining what you did and I'll happily have a look.
If there is an issue describing what you're fixing already, please reference the issue.

If you want to add a feature, please open an issue beforehand so we can discuss if the feature is needed and how to design an implement it.

## Use of AI and agents

I'm not opposed to merging AI generated contributions, however I'd like to raise awareness for the extra challenges agentic coding will create for maintainers:

-  Please don't let your agent hunt and fix possible issues just because you can. Focus on real world issues that affect your setup.
-  Curb the addition of test cases. Agents love to write highly specific and lengthy test cases for everything. This might sound nice - you get free tests - but from a maintainer perspective this is just more code that needs to be taken care of for a long time. Check whether the signal to noise ratio in your test is high enough to justify adding it to the repo. If it's more than a simple unit test comparing the ouput of a function against some expectations, I probably do not need it.
-  Make sure the PR description is concise and gets to the point quickly, ideally write it yourself. I don't want to spend more time than needed reading lengthy LLM output that tells very little.

Finally, please be transparent about your use of AI, it helps in judging what's to be reviewed.
